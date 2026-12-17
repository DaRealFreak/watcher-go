package x_transaction_id

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Animation keys captured from the x-web transaction script running in a browser (2026-12).
// The script animates a <div> with the Web Animations API and reads the computed style back,
// so the browser is the reference for every rounding and clamping detail.
func TestAnimateMatchesBrowser(t *testing.T) {
	tests := []struct {
		name      string
		row       []int
		frameTime float64
		want      string
	}{
		{
			name:      "plain interpolation",
			row:       []int{60, 182, 223, 14, 160, 235, 189, 87, 171, 36, 220},
			frameTime: 220,
			want:      "39b5e00f5c28f5c28f5c04a3d70a3d70a3c04a3d70a3d70a3c0f5c28f5c28f5c00",
		},
		{
			name:      "start of the animation",
			row:       []int{25, 148, 84, 62, 151, 191, 108, 128, 76, 202, 139},
			frameTime: 0,
			want:      "199454100100",
		},
		// Regression: an easing curve dipping below zero pushes a color channel above 255.
		// Browsers clamp it to 255; we emitted "10c", which made X reject the transaction id
		// (empty 404 on SearchTimeline) for roughly one in eight site verification keys.
		{
			name:      "blue channel overshoots 255",
			row:       []int{109, 85, 254, 34, 222, 80, 192, 36, 101, 106, 51},
			frameTime: 240,
			want:      "734aff0eb851eb851eb880666666666666680666666666666680eb851eb851eb8800",
		},
		{
			name:      "blue channel overshoots 255 on a steep curve",
			row:       []int{229, 78, 250, 138, 225, 28, 197, 44, 67, 243, 95},
			frameTime: 60,
			want:      "e849ff0fae147ae147ae02e147ae147ae1402e147ae147ae140fae147ae147ae00",
		},
		// Regression: the easing curve was only solved to 1e-5, which flipped values sitting next to
		// a rounding boundary (rotation 0.12499 -> 0.13, color 50.49 -> 51) for about 1 in 250 keys.
		{
			name:      "rotation next to a rounding boundary",
			row:       []int{51, 48, 224, 49, 183, 121, 124, 211, 254, 79, 199},
			frameTime: 120,
			want:      "3335dc0fd70a3d70a3d701eb851eb851eb801eb851eb851eb80fd70a3d70a3d700",
		},
		{
			name:      "color next to a rounding boundary",
			row:       []int{55, 40, 240, 35, 236, 113, 7, 3, 210, 187, 172},
			frameTime: 180,
			want:      "3254d30f5c28f5c28f5c0428f5c28f5c290428f5c28f5c290f5c28f5c28f5c00",
		},
	}

	h := &XTransactionIdHandler{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := h.animate(tt.row, tt.frameTime/4096)

			assert.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
