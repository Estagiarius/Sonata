package components

import (
	"math"
	"strings"
)

// sparkBlocks define a escala crescente de 8 blocos verticais Unicode Block Elements
// (U+2581..U+2588: ▁▂▃▄▅▆▇█) permitida pelo RNF-02 (Seção 4.3).
var sparkBlocks = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// isFinite informa se v é um número de ponto flutuante finito (não NaN nem ±Inf),
// protegendo cálculos de autoescala em RenderSparkline (RNF-06).
func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// RenderSparkline renderiza uma série numérica como gráfico compacto em linha usando
// elementos de bloco do RNF-02 (▁▂▃▄▅▆▇█), utilizado no rastreador de saúde pessoal
// para sono, humor e energia (RF-PSI-05, Seção 4.3). Quando maxVal <= minVal ou algum
// limite é não finito (NaN/±Inf), calcula a escala automaticamente a partir dos valores
// finitos de values; trata -Inf como bloco mínimo ('▁'), +Inf como bloco máximo ('█')
// e NaN ou séries constantes com degradação segura (RNF-06).
func RenderSparkline(values []float64, minVal, maxVal float64) string {
	if len(values) == 0 {
		return ""
	}

	if !isFinite(minVal) || !isFinite(maxVal) || maxVal <= minVal {
		hasFinite := false
		for _, v := range values {
			if !isFinite(v) {
				continue
			}
			if !hasFinite {
				minVal = v
				maxVal = v
				hasFinite = true
				continue
			}
			if v < minVal {
				minVal = v
			}
			if v > maxVal {
				maxVal = v
			}
		}
		if !hasFinite {
			minVal = 0
			maxVal = 0
		}
	}

	var b strings.Builder
	b.Grow(len(values) * 3)

	span := maxVal - minVal
	for _, v := range values {
		if math.IsInf(v, -1) {
			b.WriteRune(sparkBlocks[0])
			continue
		}
		if math.IsInf(v, 1) {
			b.WriteRune(sparkBlocks[len(sparkBlocks)-1])
			continue
		}
		if math.IsNaN(v) {
			b.WriteRune(sparkBlocks[3])
			continue
		}

		var norm float64
		if !isFinite(span) && span > 0 {
			// Evita NaN em diferenças extremas próximas a ±math.MaxFloat64 (RNF-06).
			halfSpan := maxVal/2 - minVal/2
			norm = (v/2 - minVal/2) / halfSpan
		} else {
			if span <= 0 || math.IsNaN(span) {
				if v == 0 {
					b.WriteRune(sparkBlocks[0])
				} else {
					b.WriteRune(sparkBlocks[3])
				}
				continue
			}
			norm = (v - minVal) / span
		}

		if math.IsNaN(norm) || norm < 0 {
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
