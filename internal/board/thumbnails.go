package board

import (
	"bytes"
	"image"
	"image/color"
	stddraw "image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"sync"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	thumbnailSide  = 480
	thumbnailsKept = 500 // as many as the Library lists
)

// thumbnails keeps small copies of Library pictures while the Host runs.
type thumbnails struct {
	mu   sync.Mutex // also keeps a full grid from decoding every picture at once
	rows map[string][]byte
}

// of returns the picture itself when no smaller copy can be made.
func (t *thumbnails) of(id string, data []byte) []byte {
	if t == nil {
		return data
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if small, found := t.rows[id]; found {
		return small
	}
	small := shrink(data)
	if t.rows == nil || len(t.rows) >= thumbnailsKept {
		t.rows = map[string][]byte{}
	}
	t.rows[id] = small
	return small
}

func shrink(data []byte) []byte {
	picture, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	width, height := picture.Bounds().Dx(), picture.Bounds().Dy()
	longest := max(width, height)
	if longest <= thumbnailSide {
		return data
	}
	small := image.NewRGBA(image.Rect(0, 0, max(1, width*thumbnailSide/longest), max(1, height*thumbnailSide/longest)))
	stddraw.Draw(small, small.Bounds(), image.NewUniform(color.White), image.Point{}, stddraw.Src)
	xdraw.ApproxBiLinear.Scale(small, small.Bounds(), picture, picture.Bounds(), stddraw.Over, nil)
	var out bytes.Buffer
	if jpeg.Encode(&out, small, &jpeg.Options{Quality: 82}) != nil || out.Len() >= len(data) {
		return data
	}
	return out.Bytes()
}
