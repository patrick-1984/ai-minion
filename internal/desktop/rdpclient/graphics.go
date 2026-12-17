package rdpclient

import (
	"image"

	"github.com/gen2brain/rdp"
)

// Bound the combined retained surfaces, tiles and glyphs before the
// compositor allocates. The output picture and canvas have their own
// geometry limits. A peer can replace a slot without growing the budget.
const surfacePixels = 24 << 20 // four bytes per pixel

type graphics struct {
	*rdp.Compositor
	client        *Client
	presented     bool
	surfaces      map[uint16]image.Rectangle
	tiles, glyphs map[uint16]int
	pixels        int
}

func newGraphics(c *Client) *graphics {
	gfx := &graphics{Compositor: rdp.NewCompositor(), client: c,
		surfaces: make(map[uint16]image.Rectangle), tiles: make(map[uint16]int), glyphs: make(map[uint16]int)}
	gfx.OnFrame = func(damage image.Rectangle) {
		pix, width, height := gfx.Picture()
		if len(pix) == 0 {
			return
		}
		if !gfx.presented {
			for i := 3; i < len(pix); i += 4 {
				if pix[i] != 0 {
					gfx.presented = true
					break
				}
			}
			if !gfx.presented {
				return
			}
		}
		c.publishPixels(&image.RGBA{Pix: pix, Stride: width * 4, Rect: image.Rect(0, 0, width, height)}, damage)
	}
	return gfx
}

func (g *graphics) ResetGraphics(width, height int) {
	if g.client.failure != nil || !validGeometry(width, height) {
		g.client.failure = errProtocol
		return
	}
	g.client.frame = nil
	g.presented = false
	clear(g.surfaces)
	clear(g.tiles)
	// The compositor retains glyphs across a graphics reset.
	g.pixels = 0
	for _, size := range g.glyphs {
		g.pixels += size
	}
	g.Compositor.ResetGraphics(width, height)
}

func (g *graphics) reserve(old, next int) bool {
	if g.client.failure != nil || g.pixels-old+next > surfacePixels {
		g.client.failure = errProtocol
		return false
	}
	g.pixels += next - old
	return true
}

func (g *graphics) CreateSurface(id uint16, width, height int) {
	old := g.surfaces[id]
	if !validGeometry(width, height) || !g.reserve(old.Dx()*old.Dy(), width*height) {
		g.client.failure = errProtocol
		return
	}
	g.surfaces[id] = image.Rect(0, 0, width, height)
	g.Compositor.CreateSurface(id, width, height)
}

func (g *graphics) DeleteSurface(id uint16) {
	old := g.surfaces[id]
	g.pixels -= old.Dx() * old.Dy()
	delete(g.surfaces, id)
	g.Compositor.DeleteSurface(id)
}

func (g *graphics) cache(cache map[uint16]int, id, index uint16, rect image.Rectangle) bool {
	r := rect.Intersect(g.surfaces[id])
	if r.Empty() {
		return false
	}
	size := r.Dx() * r.Dy()
	if !g.reserve(cache[index], size) {
		return false
	}
	cache[index] = size
	return true
}

func (g *graphics) SurfaceToCache(id uint16, rect image.Rectangle, slot uint16) {
	if g.cache(g.tiles, id, slot, rect) {
		g.Compositor.SurfaceToCache(id, rect, slot)
	}
}

func (g *graphics) EvictCache(slot uint16) {
	g.pixels -= g.tiles[slot]
	delete(g.tiles, slot)
	g.Compositor.EvictCache(slot)
}

func (g *graphics) StoreGlyph(index uint16, id uint16, rect image.Rectangle) {
	if g.cache(g.glyphs, id, index, rect) {
		g.Compositor.StoreGlyph(index, id, rect)
	}
}
