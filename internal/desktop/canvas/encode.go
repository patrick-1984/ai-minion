package canvas

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"sync"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const maxImageBytes = ops.RDPMaxImageBytes

var (
	encodingSlots = make(chan struct{}, 4)
	errImageSize  = errors.New("desktop image exceeds byte budget")
	encoderPool   pngPool
)

type pngPool struct{ sync.Pool }

func (p *pngPool) Get() *png.EncoderBuffer {
	buffer, _ := p.Pool.Get().(*png.EncoderBuffer)
	return buffer
}

func (p *pngPool) Put(buffer *png.EncoderBuffer) { p.Pool.Put(buffer) }

// capture rechecks the observation after acquiring a shared encoding slot.
// A returned image stays associated with the revision from which it was copied.
func (c *Canvas) capture(ctx context.Context, args ops.RDPObserveArgs) (ops.RDPObserveResult, bool, error) {
	select {
	case encodingSlots <- struct{}{}:
		defer func() { <-encodingSlots }()
	case <-c.done:
		return ops.RDPObserveResult{}, false, ErrClosed
	case <-ctx.Done():
		return ops.RDPObserveResult{}, false, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return ops.RDPObserveResult{}, false, err
	}

	c.mu.Lock()
	plan, err := c.planLocked(args)
	if err != nil || plan.result.Reset || plan.image.Empty() {
		c.mu.Unlock()
		return plan.result, err == nil && !plan.result.Reset, err
	}
	width, height := plan.image.Dx(), plan.image.Dy()
	if args.MaxWidth != 0 && args.MaxWidth < plan.view.Dx() {
		width = max(1, (width*args.MaxWidth+plan.view.Dx()-1)/plan.view.Dx())
		height = max(1, (height*args.MaxWidth+plan.view.Dx()-1)/plan.view.Dx())
	}
	frame := sample(c.frame, plan.image, width, height)
	c.mu.Unlock()

	format, data, width, height, err := encode(ctx, frame)
	if err != nil {
		return ops.RDPObserveResult{}, false, err
	}
	c.mu.Lock()
	closed, currentLayout := c.closed, c.layout
	c.mu.Unlock()
	if closed {
		return ops.RDPObserveResult{}, false, ErrClosed
	}
	if plan.result.Layout != currentLayout {
		return ops.RDPObserveResult{}, true, nil
	}
	if err := ctx.Err(); err != nil {
		return ops.RDPObserveResult{}, false, err
	}

	result := plan.result
	result.X, result.Y = plan.image.Min.X, plan.image.Min.Y
	result.Width, result.Height = plan.image.Dx(), plan.image.Dy()
	result.PixelWidth, result.PixelHeight = width, height
	result.Format = format
	result.Image = data
	return result, false, nil
}

func sample(src *image.RGBA, rect image.Rectangle, width, height int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	if width == rect.Dx() && height == rect.Dy() {
		for y := 0; y < height; y++ {
			from := src.PixOffset(rect.Min.X, rect.Min.Y+y)
			copy(out.Pix[y*out.Stride:(y+1)*out.Stride], src.Pix[from:from+width*4])
		}
		return out
	}

	// Nearest-neighbor sampling retains the colors of small text and controls.
	for y := 0; y < height; y++ {
		sourceY := rect.Min.Y + y*rect.Dy()/height
		for x := 0; x < width; x++ {
			sourceX := rect.Min.X + x*rect.Dx()/width
			from := src.PixOffset(sourceX, sourceY)
			to := y*out.Stride + x*4
			copy(out.Pix[to:to+4], src.Pix[from:from+4])
		}
	}
	return out
}

type limitedBuffer struct {
	ctx context.Context
	buf bytes.Buffer
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > maxImageBytes-b.buf.Len() {
		return 0, errImageSize
	}
	return b.buf.Write(p)
}

func encode(ctx context.Context, frame *image.RGBA) (format, data string, width, height int, err error) {
	buf := limitedBuffer{ctx: ctx}
	pngEncoder := png.Encoder{CompressionLevel: png.BestSpeed, BufferPool: &encoderPool}
	err = pngEncoder.Encode(&buf, frame)
	if err == nil {
		return "png", base64.StdEncoding.EncodeToString(buf.buf.Bytes()), frame.Rect.Dx(), frame.Rect.Dy(), nil
	}
	if !errors.Is(err, errImageSize) {
		return "", "", 0, 0, err
	}

	for {
		if err = ctx.Err(); err != nil {
			return "", "", 0, 0, err
		}
		buf.buf.Reset()
		err = jpeg.Encode(&buf, frame, &jpeg.Options{Quality: 76})
		if err == nil {
			return "jpeg", base64.StdEncoding.EncodeToString(buf.buf.Bytes()), frame.Rect.Dx(), frame.Rect.Dy(), nil
		}
		if !errors.Is(err, errImageSize) || (frame.Rect.Dx() == 1 && frame.Rect.Dy() == 1) {
			return "", "", 0, 0, err
		}
		frame = sample(frame, frame.Rect, max(1, frame.Rect.Dx()*3/4), max(1, frame.Rect.Dy()*3/4))
	}
}
