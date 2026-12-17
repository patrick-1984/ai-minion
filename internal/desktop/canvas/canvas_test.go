package canvas

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const testDesktopID = "018f0000-0000-7000-8000-000000000001"

var (
	dark = color.RGBA{R: 21, G: 35, B: 54, A: 255}
	lime = color.RGBA{R: 79, G: 198, B: 89, A: 255}
	rose = color.RGBA{R: 237, G: 104, B: 144, A: 255}
)

func sampleFrame(bounds image.Rectangle) *image.RGBA {
	frame := image.NewRGBA(bounds)
	fill(frame, bounds, dark)
	return frame
}

func fill(frame *image.RGBA, rect image.Rectangle, value color.RGBA) {
	draw.Draw(frame, rect, image.NewUniform(value), image.Point{}, draw.Src)
}

func observe(t testing.TB, canvas *Canvas, args ops.RDPObserveArgs) ops.RDPObserveResult {
	t.Helper()
	args.DesktopID = testDesktopID
	result, err := canvas.Observe(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func cursor(args ops.RDPObserveArgs, result ops.RDPObserveResult) ops.RDPObserveArgs {
	args.Layout, args.Since, args.Baseline = result.Layout, result.Revision, result.Baseline
	return args
}

func decode(t testing.TB, result ops.RDPObserveResult) image.Image {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(result.Image)
	if err != nil || len(raw) == 0 || len(raw) > maxImageBytes {
		t.Fatalf("image bytes=%d error=%v", len(raw), err)
	}
	frame, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if format != result.Format || frame.Bounds().Dx() != result.PixelWidth || frame.Bounds().Dy() != result.PixelHeight {
		t.Fatalf("image metadata format=%s pixels=%v, decoded %s %v", result.Format,
			image.Pt(result.PixelWidth, result.PixelHeight), format, frame.Bounds())
	}
	return frame
}

func assertPixel(t testing.TB, decoded image.Image, at image.Point, expected color.RGBA) {
	t.Helper()
	if got := color.RGBAModel.Convert(decoded.At(at.X, at.Y)); got != expected {
		t.Fatalf("pixel at %v is %v, want %v", at, got, expected)
	}
}

func updatedRect(result ops.RDPObserveResult) image.Rectangle {
	return image.Rect(result.X, result.Y, result.X+result.Width, result.Y+result.Height)
}

func TestCanvasIndependentBaselineAndPreciseCrop(t *testing.T) {
	can := New(testDesktopID)
	t.Cleanup(can.Close)
	frame := sampleFrame(image.Rect(20, 10, 340, 250)).SubImage(image.Rect(23, 12, 340, 250)).(*image.RGBA)
	focus := ops.RDPObserveArgs{X: 75, Y: 40, Width: 80, Height: 60}
	can.Paint(frame, image.Rectangle{})
	initial := observe(t, can, focus)
	if !initial.Keyframe || initial.Format != "png" || initial.DesktopID != testDesktopID ||
		initial.Layout != 1 || initial.Revision != 1 || initial.ScreenWidth != 317 || initial.ScreenHeight != 238 ||
		initial.ViewX != 75 || initial.ViewY != 40 || initial.ViewWidth != 80 || initial.ViewHeight != 60 ||
		updatedRect(initial) != image.Rect(75, 40, 155, 100) {
		t.Fatalf("unexpected keyframe metadata: layout=%d revision=%d rect=%v format=%s",
			initial.Layout, initial.Revision, updatedRect(initial), initial.Format)
	}
	assertPixel(t, decode(t, initial), image.Pt(79, 59), dark)
	focus = cursor(focus, initial)
	full := cursor(ops.RDPObserveArgs{}, observe(t, can, ops.RDPObserveArgs{}))

	// Two disjoint changes in the reported bounding rectangle occur on either
	// side of the crop. Neither creates a new image for this viewer.
	fill(frame, image.Rect(30, 30, 40, 200).Add(frame.Rect.Min), lime)
	fill(frame, image.Rect(180, 30, 200, 200).Add(frame.Rect.Min), rose)
	can.Paint(frame, frame.Rect)

	idle := observe(t, can, focus)
	if !idle.Unchanged || idle.Image != "" || idle.Revision != 2 || idle.Baseline == initial.Baseline {
		t.Fatalf("outside-crop damage produced unexpected update: unchanged=%t rev=%d pixels=%v",
			idle.Unchanged, idle.Revision, updatedRect(idle))
	}
	focus = cursor(focus, idle)
	fullUpdate := observe(t, can, full)
	if fullUpdate.Keyframe || updatedRect(fullUpdate) != image.Rect(30, 30, 200, 200) {
		t.Fatalf("independent desktop delta %v keyframe=%v", updatedRect(fullUpdate), fullUpdate.Keyframe)
	}

	fill(frame, image.Rect(73, 42, 87, 50).Add(frame.Rect.Min), rose)
	can.Paint(frame, image.Rect(70, 38, 90, 54).Add(frame.Rect.Min))
	delta := observe(t, can, focus)
	if delta.Keyframe || delta.Unchanged || updatedRect(delta) != image.Rect(75, 42, 87, 50) ||
		delta.Revision != 3 || delta.PixelWidth != 12 || delta.PixelHeight != 8 {
		t.Fatalf("unexpected crop delta layout=%d revision=%d rect=%v keyframe=%t",
			delta.Layout, delta.Revision, updatedRect(delta), delta.Keyframe)
	}
	assertPixel(t, decode(t, delta), image.Pt(0, 0), rose)
	assertPixel(t, decode(t, delta), image.Pt(11, 7), rose)

	// Duplicate recording and reuse of the decoder's buffer after the callback
	// cannot advance the canvas or change the copied pixels.
	can.Paint(frame, frame.Rect)
	fill(frame, frame.Rect, lime)
	idle = observe(t, can, cursor(focus, delta))
	if !idle.Unchanged || idle.Revision != delta.Revision {
		t.Fatalf("identical paint changed revision: %d", idle.Revision)
	}
	assertPixel(t, decode(t, observe(t, can, ops.RDPObserveArgs{})), image.Pt(0, 0), dark)
}

func TestCanvasResetsLayoutAndRebasesStaleObservers(t *testing.T) {
	can := New(testDesktopID)
	t.Cleanup(can.Close)
	frame := sampleFrame(image.Rect(0, 0, 320, 240))
	can.Paint(frame, frame.Rect)
	full := cursor(ops.RDPObserveArgs{}, observe(t, can, ops.RDPObserveArgs{}))
	focus := ops.RDPObserveArgs{X: 10, Y: 20, Width: 40, Height: 30}
	focus = cursor(focus, observe(t, can, focus))

	can.Paint(sampleFrame(image.Rect(0, 0, 640, 480)), image.Rect(4, 4, 6, 6))
	reset := observe(t, can, focus)
	if !reset.Reset || reset.Image != "" || reset.Layout != 2 || reset.ScreenWidth != 640 || reset.ScreenHeight != 480 {
		t.Fatalf("unexpected resize result: reset=%t layout=%d image=%t", reset.Reset, reset.Layout, reset.Image != "")
	}
	resync := observe(t, can, full)
	if !resync.Keyframe || resync.Layout != 2 || updatedRect(resync) != image.Rect(0, 0, 640, 480) {
		t.Fatalf("unexpected resize keyframe: layout=%d rect=%v", resync.Layout, updatedRect(resync))
	}
	assertPixel(t, decode(t, resync), image.Pt(639, 479), dark)
	newFocus := observe(t, can, ops.RDPObserveArgs{Layout: 2, X: 4, Y: 6, Width: 32, Height: 12, MaxWidth: 8})
	if !newFocus.Keyframe || newFocus.PixelWidth != 8 || newFocus.PixelHeight != 3 {
		t.Fatalf("scaled crop returned %dx%d", newFocus.PixelWidth, newFocus.PixelHeight)
	}
	assertPixel(t, decode(t, newFocus), image.Pt(7, 2), dark)

	can.Paint(&image.RGBA{Rect: image.Rect(0, 0, 5000, 2160)}, image.Rectangle{})
	layout, _, width, height := can.Geometry()
	if layout != 3 || width != 0 || height != 0 {
		t.Fatalf("unsupported framebuffer retained stale dimensions %dx%d layout=%d", width, height, layout)
	}
	if _, err := can.Observe(context.Background(), ops.RDPObserveArgs{DesktopID: testDesktopID}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unsupported framebuffer error=%v", err)
	}
}

func TestCanvasBaselineBoundToRevisionAreaAndScale(t *testing.T) {
	can := New(testDesktopID)
	t.Cleanup(can.Close)
	frame := sampleFrame(image.Rect(0, 0, 320, 240))
	can.Paint(frame, frame.Rect)
	initial := ops.RDPObserveArgs{X: 13, Y: 20, Width: 40, Height: 30}
	baseline := cursor(initial, observe(t, can, initial))
	fill(frame, image.Rect(13, 20, 23, 24), lime)
	can.Paint(frame, frame.Rect)
	for _, tc := range []struct {
		name   string
		mutate func(*ops.RDPObserveArgs)
	}{
		{"missing token", func(a *ops.RDPObserveArgs) { a.Baseline = "" }},
		{"foreign viewport", func(a *ops.RDPObserveArgs) { a.X++ }},
		{"different scale", func(a *ops.RDPObserveArgs) { a.MaxWidth = 32 }},
		{"wrong revision", func(a *ops.RDPObserveArgs) { a.Since++ }},
		{"future revision", func(a *ops.RDPObserveArgs) { a.Since += 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := baseline
			tc.mutate(&args)
			if result := observe(t, can, args); !result.Keyframe || result.Image == "" {
				t.Fatal("incomparable observer did not get a keyframe")
			}
		})
	}

	// Once the bounded journal wraps, a lagged client recovers with a keyframe.
	for i := 0; i <= maxHistory; i++ {
		value := rose
		if i%2 == 0 {
			value = lime
		}
		frame.SetRGBA(0, 0, value)
		can.Paint(frame, image.Rect(0, 0, 1, 1))
	}
	if result := observe(t, can, baseline); !result.Keyframe || result.Image == "" {
		t.Fatal("lagged observer did not get a keyframe")
	}
}

func TestCanvasObserveWaitsOnlyForRelevantChanges(t *testing.T) {
	can := New(testDesktopID)
	t.Cleanup(can.Close)
	frame := sampleFrame(image.Rect(0, 0, 320, 240))
	can.Paint(frame, frame.Rect)
	focus := ops.RDPObserveArgs{X: 100, Y: 50, Width: 50, Height: 50}
	focus = cursor(focus, observe(t, can, focus))
	focus.WaitMS = 2000

	type response struct {
		result ops.RDPObserveResult
		err    error
	}
	wait := func(ctx context.Context) <-chan response {
		ch := make(chan response, 1)
		go func() {
			args := focus
			args.DesktopID = testDesktopID
			result, err := can.Observe(ctx, args)
			ch <- response{result, err}
		}()
		return ch
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	awaiting := wait(ctx)
	fill(frame, image.Rect(0, 0, 50, 50), lime)
	can.Paint(frame, frame.Rect)
	select {
	case got := <-awaiting:
		t.Fatalf("outside-crop damage woke the observer: %v", got.err)
	case <-time.After(20 * time.Millisecond):
	}

	fill(frame, image.Rect(102, 54, 105, 60), rose)
	can.Paint(frame, frame.Rect)
	select {
	case got := <-awaiting:
		if got.err != nil || updatedRect(got.result) != image.Rect(102, 54, 105, 60) || got.result.Keyframe {
			t.Fatalf("wrong wakeup rect=%v error=%v", updatedRect(got.result), got.err)
		}
		focus = cursor(focus, got.result)
	case <-ctx.Done():
		t.Fatal("observer did not wake for relevant damage")
	}

	focus.WaitMS = 15
	if timed := observe(t, can, focus); !timed.Unchanged || timed.Image != "" {
		t.Fatal("idle observation produced pixels")
	}
	focus.WaitMS = 2000
	cancellable, stop := context.WithCancel(context.Background())
	cancelled := wait(cancellable)
	stop()
	if got := <-cancelled; !errors.Is(got.err, context.Canceled) {
		t.Fatalf("cancelled observation error=%v", got.err)
	}
	shutdown := wait(ctx)
	can.Close()
	if got := <-shutdown; !errors.Is(got.err, ErrClosed) {
		t.Fatalf("closed observation error=%v", got.err)
	}
}

func TestCanvasValidation(t *testing.T) {
	can := New(testDesktopID)
	t.Cleanup(can.Close)
	frame := sampleFrame(image.Rect(0, 0, 320, 240))
	can.Paint(frame, frame.Rect)
	for _, args := range []ops.RDPObserveArgs{
		{X: -1}, {X: 1}, {Width: 20}, {Height: 20},
		{X: math.MaxInt, Width: math.MaxInt, Height: 2},
		{X: 300, Width: 21, Height: 40}, {Y: 235, Width: 20, Height: 6},
		{Layout: -1}, {Since: -1}, {MaxWidth: -1}, {WaitMS: 10001},
	} {
		args.DesktopID = testDesktopID
		if _, err := can.Observe(context.Background(), args); !errors.Is(err, ops.ErrInvalidArgument) {
			t.Fatalf("args %+v: %v", args, err)
		}
	}
	if _, err := can.Observe(context.Background(), ops.RDPObserveArgs{
		DesktopID: "018f0000-0000-7000-8000-000000000002",
	}); !errors.Is(err, ops.ErrInvalidArgument) {
		t.Fatalf("mismatched desktop ID error=%v", err)
	}
	status := observe(t, can, ops.RDPObserveArgs{MetadataOnly: true, WaitMS: 500})
	if status.Layout != 1 || status.Revision != 1 || status.ViewWidth != 320 || status.Image != "" ||
		status.Baseline != "" || status.Keyframe {
		t.Fatalf("unexpected metadata-only response: %+v", status)
	}
}

func noisyFrame(width, height int, seed uint64) *image.RGBA {
	frame := image.NewRGBA(image.Rect(0, 0, width, height))
	rng := rand.New(rand.NewPCG(seed, seed+1))
	for i := 0; i < len(frame.Pix); i += 4 {
		binaryPixel := rng.Uint32()
		frame.Pix[i+0] = byte(binaryPixel)
		frame.Pix[i+1] = byte(binaryPixel >> 8)
		frame.Pix[i+2] = byte(binaryPixel >> 16)
		frame.Pix[i+3] = 255
	}
	return frame
}

func TestCanvasSceneFitsImageBudget(t *testing.T) {
	can := New(testDesktopID)
	t.Cleanup(can.Close)
	scene := noisyFrame(1920, 1080, 1)
	can.Paint(scene, scene.Rect)
	result := observe(t, can, ops.RDPObserveArgs{})
	if result.Format != "jpeg" || !result.Keyframe || result.PixelWidth >= 1920 ||
		updatedRect(result) != scene.Rect || len(result.Image) > base64.StdEncoding.EncodedLen(maxImageBytes) {
		t.Fatalf("unexpected scene fallback: %s %dx%d %d bytes", result.Format,
			result.PixelWidth, result.PixelHeight, len(result.Image))
	}
	decode(t, result)
}

func TestCanvasEncodingWaitHonorsResizeAndClose(t *testing.T) {
	// Occupy the encoder so the observation must revalidate after it acquires
	// a slot. The canvas remains free to paint and close while it is waiting.
	saturate := func() func() {
		for range cap(encodingSlots) {
			encodingSlots <- struct{}{}
		}
		return func() {
			for range cap(encodingSlots) {
				<-encodingSlots
			}
		}
	}

	t.Run("resize", func(t *testing.T) {
		can := New(testDesktopID)
		t.Cleanup(can.Close)
		frame := sampleFrame(image.Rect(0, 0, 320, 240))
		can.Paint(frame, frame.Rect)
		release := saturate()
		defer func() {
			if release != nil {
				release()
			}
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		type resultAndError struct {
			result ops.RDPObserveResult
			err    error
		}
		completed := make(chan resultAndError, 1)
		go func() {
			result, err := can.Observe(ctx, ops.RDPObserveArgs{
				DesktopID: testDesktopID, Layout: 1, X: 20, Y: 30, Width: 40, Height: 50,
			})
			completed <- resultAndError{result, err}
		}()
		select {
		case <-completed:
			t.Fatal("focused image completed without an encoding slot")
		case <-time.After(15 * time.Millisecond):
		}

		resized := sampleFrame(image.Rect(0, 0, 400, 300))
		can.Paint(resized, resized.Rect)
		release()
		release = nil
		got := <-completed
		if got.err != nil || !got.result.Reset || got.result.Layout != 2 || got.result.Image != "" {
			t.Fatalf("queued crop retained obsolete layout: error=%v reset=%t layout=%d image=%t",
				got.err, got.result.Reset, got.result.Layout, got.result.Image != "")
		}
	})

	t.Run("close", func(t *testing.T) {
		can := New(testDesktopID)
		t.Cleanup(can.Close)
		frame := sampleFrame(image.Rect(0, 0, 320, 240))
		can.Paint(frame, frame.Rect)
		release := saturate()
		defer release()

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		completed := make(chan error, 1)
		go func() {
			_, err := can.Observe(ctx, ops.RDPObserveArgs{DesktopID: testDesktopID})
			completed <- err
		}()
		can.Close()
		if err := <-completed; !errors.Is(err, ErrClosed) {
			t.Fatalf("close while waiting for an encoding slot: %v", err)
		}
	})
}
