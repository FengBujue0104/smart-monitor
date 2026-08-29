package main

// 生成 smonitor.ico：深灰硬盘盘体 + 盘片圆环 + 绿色指示灯。
// 纯 stdlib，无需图像依赖。输出 32/48/64 三档尺寸。

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"os"
)

var (
	bodyFill  = color.RGBA{0x2B, 0x34, 0x40, 0xFF} // 深灰蓝盘体
	bodyEdge  = color.RGBA{0x17, 0x1C, 0x24, 0xFF} // 边线
	platter   = color.RGBA{0x3E, 0x4A, 0x5A, 0xFF} // 盘片
	platterIn = color.RGBA{0x8A, 0x97, 0xA8, 0xFF} // 轴心
	led       = color.RGBA{0x3F, 0xA7, 0x6A, 0xFF} // 指示灯
	transparent = color.RGBA{0, 0, 0, 0}
)

func inCircle(px, py, cx, cy, r float64) bool {
	dx, dy := px-cx, py-cy
	return dx*dx+dy*dy <= r*r
}

func inRoundedRect(px, py, x0, y0, x1, y1, rad float64) bool {
	if px < x0 || px > x1 || py < y0 || py > y1 {
		return false
	}
	// 四角圆化
	cx := math.Max(x0, math.Min(px, x1-rad))
	cy := math.Max(y0, math.Min(py, y1-rad))
	_ = cx
	_ = cy
	// 简化：仅处理左下/右下圆角（顶部直角更像硬盘盒）
	corners := [][2]float64{
		{x1 - rad, y1 - rad}, // 右下
		{x0 + rad, y1 - rad}, // 左下
	}
	for _, c := range corners {
		inCornerX := (px < x0+rad && c[0] == x0+rad) || (px > x1-rad && c[0] == x1-rad)
		inCornerY := py > y1-rad
		if inCornerX && inCornerY {
			dx, dy := px-c[0], py-c[1]
			if dx*dx+dy*dy > rad*rad {
				return false
			}
		}
	}
	return true
}

func draw(size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	s := float64(size) / 32.0
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			c := transparent
			switch {
			case inCircle(px, py, 13*s, 17.5*s, 6.5*s):
				c = platter
			case inCircle(px, py, 13*s, 17.5*s, 2.6*s):
				c = platterIn
			case inCircle(px, py, 25.5*s, 23*s, 1.6*s):
				c = led
			case inRoundedRect(px, py, 3*s, 8*s, 29*s, 26*s, 3*s):
				c = bodyFill
			case inRoundedRect(px, py, 2.4*s, 7.4*s, 29.6*s, 26.6*s, 3.6*s):
				c = bodyEdge
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// encodeICO 把多张 RGBA 图打包为 ICO（32bpp BMP 载荷，底上行 + 全零 AND 掩码）。
func encodeICO(imgs []*image.RGBA) []byte {
	var out []byte
	u16 := func(v uint16) { var b [2]byte; binary.LittleEndian.PutUint16(b[:], v); out = append(out, b[:]...) }
	u32 := func(v uint32) { var b [4]byte; binary.LittleEndian.PutUint32(b[:], v); out = append(out, b[:]...) }

	u16(0) // reserved
	u16(1) // type: icon
	u16(uint16(len(imgs)))

	type entry struct {
		data   []byte
		width  int
		offset uint32
	}
	entries := make([]entry, len(imgs))
	for i, img := range imgs {
		w := img.Bounds().Dx()
		h := img.Bounds().Dy()
		pixels := make([]byte, w*h*4)
		// 自底向上写 BGRA
		for y := h - 1; y >= 0; y-- {
			for x := 0; x < w; x++ {
				r, g, b, a := img.At(x, y).RGBA()
				o := ((h-1-y)*w + x) * 4
				pixels[o+0] = byte(b >> 8)
				pixels[o+1] = byte(g >> 8)
				pixels[o+2] = byte(r >> 8)
				pixels[o+3] = byte(a >> 8)
			}
		}
		maskRow := ((w + 31) / 32) * 4
		mask := make([]byte, maskRow*h)

		// BITMAPINFOHEADER（biHeight = 2*h）
		hdr := make([]byte, 40)
		binary.LittleEndian.PutUint32(hdr[0:], 40)
		binary.LittleEndian.PutUint32(hdr[4:], uint32(w))
		binary.LittleEndian.PutUint32(hdr[8:], uint32(2*h))
		binary.LittleEndian.PutUint16(hdr[12:], 1)
		binary.LittleEndian.PutUint16(hdr[14:], 32)
		binary.LittleEndian.PutUint32(hdr[20:], uint32(len(pixels)+len(mask)))

		entries[i].data = append(hdr, pixels...)
		entries[i].data = append(entries[i].data, mask...)
		entries[i].width = w
	}

	offset := uint32(6 + 16*len(entries))
	for i := range entries {
		entries[i].offset = offset
		offset += uint32(len(entries[i].data))
	}
	for _, e := range entries {
		out = append(out, byte(e.width%256), byte(e.width%256), 0, 0)
		u16(1)  // planes
		u16(32) // bpp
		u32(uint32(len(e.data)))
		u32(e.offset)
	}
	for _, e := range entries {
		out = append(out, e.data...)
	}
	return out
}

func main() {
	var imgs []*image.RGBA
	for _, size := range []int{32, 48, 64} {
		imgs = append(imgs, draw(size))
	}
	if err := os.WriteFile(os.Args[1], encodeICO(imgs), 0644); err != nil {
		panic(err)
	}
}
