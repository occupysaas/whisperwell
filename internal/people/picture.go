package people

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"regexp"
	"strconv"
)

// Pictures is where the addresses of pictures of people begin. They are ours, so nobody
// else learns who uses the server.
const Pictures = "/user_avatars/1/"

// PictureSQL is the name of the picture of the person u, or null.
const PictureSQL = "(SELECT name FROM user_pictures WHERE user_pictures.user_id = u.user_id)"

// Picture is the address of someone's picture. Without a name it's the one that we draw.
func Picture(id int64, name *string, medium bool) string {
	at := fmt.Sprintf("%suser-%d", Pictures, id)
	if name != nil {
		at = Pictures + *name
	}
	if medium {
		at += "-medium"
	}
	return at + ".png"
}

// PictureName is what stands between Pictures and the end of an address.
var PictureName = regexp.MustCompile(`^(?:user-([1-9][0-9]{0,17})|([0-9a-f]{40}))(-medium)?\.png$`)

// Drawn is the picture of someone who chose none: a pattern in a color, the same each time.
// Any number has one, so it doesn't say whether there is such a person.
func Drawn(id int64, medium bool) image.Image {
	seed := sha256.Sum256([]byte("picture " + strconv.FormatInt(id, 10)))
	// Dark enough to be seen on white, and light enough on black.
	colors := []color.RGBA{{0xc2, 0x41, 0x0c, 255}, {0xb4, 0x53, 0x09, 255}, {0x4d, 0x7c, 0x0f, 255}, {0x15, 0x80, 0x3d, 255}, {0x0f, 0x76, 0x6e, 255},
		{0x03, 0x69, 0xa1, 255}, {0x1d, 0x4e, 0xd8, 255}, {0x6d, 0x28, 0xd9, 255}, {0xa2, 0x1c, 0xaf, 255}, {0xbe, 0x18, 0x5d, 255}}
	size := 100
	if medium {
		size = 500
	}
	const cells = 5
	m := image.NewPaletted(image.Rect(0, 0, size, size), color.Palette{color.RGBA{0xee, 0xee, 0xee, 255}, colors[int(seed[31])%len(colors)]})
	cell := size / (cells + 1) // half a cell is left at each side
	for y := range cells {
		for x := range cells {
			if seed[y*3+min(x, cells-1-x)]&1 == 0 {
				continue
			}
			for j := range cell {
				for i := range cell {
					m.SetColorIndex(cell/2+x*cell+i, cell/2+y*cell+j, 1)
				}
			}
		}
	}
	return m
}
