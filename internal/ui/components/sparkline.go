package components

import (
	"math"
	"strings"
)

// sparkBlocks define a escala crescente de 8 blocos verticais Unicode Block Elements
// (U+2581..U+2588: ▁▂▃▄▅▆▇█) permitida pelo RNF-02 (Seção 4.3).
var sparkBlocks = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// RenderSparkline renderiza uma série numérica como gráfico compacto em linha usando
// elementos de bloco do RNF-02 (▁▂▃▄▅▆▇█), utilizado no rastreador de saúde pessoal
// para sono, humor e energia (RF-PSI-05, Seção 4.3). Quando maxVal <= minVal, calcula
// a escala automaticamente a partir do mínimo e máximo válidos de values e trata
// valores NaN ou séries constantes sem causar erro (RNF-06).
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
