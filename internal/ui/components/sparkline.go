package components

import (
	"math"
	"strings"
)

var sparkBlocks = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// RenderSparkline renders a series of values using RNF-02 block elements (▁▂▃▄▅▆▇█).
// When maxVal <= minVal, it auto-scales using the minimum and maximum of values.
func RenderSparkline(values []float64, minVal, maxVal float64) string {
	if len(values) == 0 {
		return ""
	}

	if maxVal <= minVal {
		minVal = values[0]
		maxVal = values[0]
		for _, v := range values[1:] {
			if math.IsNaN(v) {
				continue
			}
			if v < minVal || math.IsNaN(minVal) {
				minVal = v
			}
			if v > maxVal || math.IsNaN(maxVal) {
				maxVal = v
			}
		}
	}

	var b strings.Builder
	b.Grow(len(values) * 3)

	span := maxVal - minVal
	for _, v := range values {
		if math.IsNaN(v) || span <= 0 {
			if v == 0 {
				b.WriteRune(sparkBlocks[0])
			} else {
				b.WriteRune(sparkBlocks[3])
			}
			continue
		}

		norm := (v - minVal) / span
		if norm < 0 {
			norm = 0
		} else if norm > 1 {
			norm = 1
		}

		idx := int(math.Round(norm * float64(len(sparkBlocks)-1)))
		if idx < 0 {
			idx = 0
		} else if idx >= len(sparkBlocks) {
			idx = len(sparkBlocks) - 1
		}
		b.WriteRune(sparkBlocks[idx])
	}

	return b.String()
}
