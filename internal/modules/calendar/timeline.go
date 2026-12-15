package calendar

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"tui-workspace/internal/contracts"
)

// validContexts define a ordem cíclica dos contextos semânticos selecionáveis no modal de eventos (RF-CAL-02).
var validContexts = []string{
	contracts.CtxPSI,
	contracts.CtxDOC,
	contracts.CtxDEV,
	contracts.CtxTDAH,
	contracts.CtxPESSOAL,
}

// timelineRow representa uma linha da agenda diária: um evento real ou uma faixa horária livre (RF-CAL-01).
type timelineRow struct {
	isSlot          bool
	startTime       time.Time
	endTime         time.Time
	event           contracts.CalendarEvent
	conflict        bool
	needsTransition bool
	nextContext     string
}

// dayMetrics agrega carga horária, sobrecarga cognitiva e conflitos de um dia (RF-CAL-04).
type dayMetrics struct {
	totalDuration time.Duration
	totalHours    float64
	overloaded    bool
	eventCount    int
	conflictCount int
}

// normalizeDate trunca t para 00:00:00 no fuso local, usando time.Now() quando zero.
func normalizeDate(t time.Time) time.Time {
	if t.IsZero() {
		t = time.Now()
	}
	loc := t.Location()
	if loc == nil {
		loc = time.Local
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// dayBounds retorna o intervalo semiaberto [início, próximo dia) correspondente a day.
func dayBounds(day time.Time) (time.Time, time.Time) {
	start := normalizeDate(day)
	return start, start.AddDate(0, 0, 1)
}

// weekStartMonday devolve a segunda-feira da semana que contém day (RF-CAL-01).
func weekStartMonday(day time.Time) time.Time {
	d := normalizeDate(day)
	offset := (int(d.Weekday()) + 6) % 7
	return d.AddDate(0, 0, -offset)
}

// monthGrid constrói a matriz de semanas (segunda a domingo) que cobre todo o mês de day (RF-CAL-01).
func monthGrid(day time.Time) [][]time.Time {
	d := normalizeDate(day)
	firstOfMonth := time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, d.Location())
	nextMonth := firstOfMonth.AddDate(0, 1, 0)
	lastOfMonth := nextMonth.AddDate(0, 0, -1)

	gridStart := weekStartMonday(firstOfMonth)
	lastOffset := (int(lastOfMonth.Weekday()) + 6) % 7
	gridEnd := lastOfMonth.AddDate(0, 0, 6-lastOffset)

	var weeks [][]time.Time
	for cur := gridStart; !cur.After(gridEnd); cur = cur.AddDate(0, 0, 7) {
		week := make([]time.Time, 7)
		for i := 0; i < 7; i++ {
			week[i] = cur.AddDate(0, 0, i)
		}
		weeks = append(weeks, week)
	}
	return weeks
}

// weekdayFullUpper retorna o nome do dia da semana em maiúsculas e ASCII estrito (RNF-02).
func weekdayFullUpper(w time.Weekday) string {
	switch w {
	case time.Sunday:
		return "DOMINGO"
	case time.Monday:
		return "SEGUNDA"
	case time.Tuesday:
		return "TERCA"
	case time.Wednesday:
		return "QUARTA"
	case time.Thursday:
		return "QUINTA"
	case time.Friday:
		return "SEXTA"
	case time.Saturday:
		return "SABADO"
	default:
		return ""
	}
}

// weekdayShort retorna a abreviação de três letras do dia da semana em ASCII (RNF-02).
func weekdayShort(w time.Weekday) string {
	switch w {
	case time.Monday:
		return "Seg"
	case time.Tuesday:
		return "Ter"
	case time.Wednesday:
		return "Qua"
	case time.Thursday:
		return "Qui"
	case time.Friday:
		return "Sex"
	case time.Saturday:
		return "Sab"
	case time.Sunday:
		return "Dom"
	default:
		return ""
	}
}

// monthShortUpper retorna a sigla de três letras do mês em maiúsculas.
func monthShortUpper(m time.Month) string {
	names := []string{
		"", "JAN", "FEV", "MAR", "ABR", "MAI", "JUN",
		"JUL", "AGO", "SET", "OUT", "NOV", "DEZ",
	}
	if int(m) >= 1 && int(m) < len(names) {
		return names[m]
	}
	return ""
}

// formatDayHeader formata o cabeçalho diário no padrão "SEGUNDA, 14 DEZ 2026" (RNF-02).
func formatDayHeader(day time.Time) string {
	d := normalizeDate(day)
	return fmt.Sprintf("%s, %02d %s %04d", weekdayFullUpper(d.Weekday()), d.Day(), monthShortUpper(d.Month()), d.Year())
}

// normalizeContextCode normaliza rótulos/tokens diversos para os códigos canônicos de contexto (RF-CAL-02).
func normalizeContextCode(ctx string, isTransition bool) string {
	if isTransition {
		return "---"
	}
	switch strings.ToUpper(strings.TrimSpace(ctx)) {
	case "PSI", "CTX_PSI", "CTX.PSI", "HEALTH_PSI":
		return contracts.CtxPSI
	case "DOC", "CTX_DOC", "CTX.DOC", "TEACHING":
		return contracts.CtxDOC
	case "DEV", "CTX_DEV", "CTX.DEV", "CODING":
		return contracts.CtxDEV
	case "TDAH", "FOCO", "CTX_TDAH", "CTX.TDAH":
		return contracts.CtxTDAH
	case "PESSOAL", "PERSONAL":
		return contracts.CtxPESSOAL
	case "---", "TRANSICAO":
		return "---"
	default:
		return contracts.CtxPESSOAL
	}
}

// mapOptionalContext mapeia valores opcionais (como CATEGORIES de .ics) retornando vazio se desconhecido (RF-CAL-05).
func mapOptionalContext(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "PSI", "CTX_PSI", "CTX.PSI", "HEALTH_PSI":
		return contracts.CtxPSI
	case "DOC", "CTX_DOC", "CTX.DOC", "TEACHING":
		return contracts.CtxDOC
	case "DEV", "CTX_DEV", "CTX.DEV", "CODING":
		return contracts.CtxDEV
	case "TDAH", "FOCO", "CTX_TDAH", "CTX.TDAH":
		return contracts.CtxTDAH
	case "PESSOAL", "PERSONAL":
		return contracts.CtxPESSOAL
	case "---":
		return "---"
	default:
		return ""
	}
}

// contextDescription retorna o rótulo descritivo da cor semântica exibido no painel de detalhes (RF-CAL-02, RNF-02).
func contextDescription(ctx string, isTransition bool) string {
	if isTransition {
		return "Transicao"
	}
	switch normalizeContextCode(ctx, false) {
	case contracts.CtxPSI:
		return "Verde Salvia"
	case contracts.CtxDOC:
		return "Azul Sereno"
	case contracts.CtxDEV:
		return "Ambar Suave"
	case contracts.CtxTDAH:
		return "Lavanda"
	case contracts.CtxPESSOAL:
		return "Pessoal"
	default:
		return "Transicao"
	}
}

// eventsForDay filtra eventos que sobrepõem o dia e os ordena por início, término e ID.
func eventsForDay(day time.Time, allEvents []contracts.CalendarEvent) []contracts.CalendarEvent {
	dayStart, dayEnd := dayBounds(day)
	var out []contracts.CalendarEvent
	for _, ev := range allEvents {
		if ev.StartTime.IsZero() {
			continue
		}
		end := ev.EndTime
		if end.IsZero() {
			end = ev.StartTime
		}
		overlaps := ev.StartTime.Before(dayEnd) && end.After(dayStart)
		instantToday := end.Equal(ev.StartTime) && !ev.StartTime.Before(dayStart) && ev.StartTime.Before(dayEnd)
		if overlaps || instantToday {
			out = append(out, ev)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].StartTime.Equal(out[j].StartTime) {
			return out[i].StartTime.Before(out[j].StartTime)
		}
		if !out[i].EndTime.Equal(out[j].EndTime) {
			return out[i].EndTime.Before(out[j].EndTime)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// computeDayMetrics soma a duração de eventos não-transição do dia (limitados às fronteiras do dia),
// conta conflitos por sobreposição e compara com o teto cognitivo diário (RF-CAL-04).
func computeDayMetrics(day time.Time, allEvents []contracts.CalendarEvent, limitHours float64) dayMetrics {
	if limitHours <= 0 {
		limitHours = 8.0
	}
	dayStart, dayEnd := dayBounds(day)
	dayEvents := eventsForDay(day, allEvents)

	var nonTrans []contracts.CalendarEvent
	var totalDur time.Duration
	for _, ev := range dayEvents {
		if ev.IsTransitionBuffer {
			continue
		}
		nonTrans = append(nonTrans, ev)
		s := ev.StartTime
		if s.Before(dayStart) {
			s = dayStart
		}
		e := ev.EndTime
		if e.After(dayEnd) {
			e = dayEnd
		}
		if e.After(s) {
			totalDur += e.Sub(s)
		}
	}

	conflicts := 0
	for i := 0; i < len(nonTrans); i++ {
		for j := i + 1; j < len(nonTrans); j++ {
			a, b := nonTrans[i], nonTrans[j]
			if a.StartTime.Before(b.EndTime) && b.StartTime.Before(a.EndTime) {
				conflicts++
			}
		}
	}

	limitDur := time.Duration(math.Round(limitHours*60)) * time.Minute
	return dayMetrics{
		totalDuration: totalDur,
		totalHours:    totalDur.Hours(),
		overloaded:    totalDur > limitDur,
		eventCount:    len(dayEvents),
		conflictCount: conflicts,
	}
}

// buildDailyRows constrói a timeline diária entre 08:00 e 20:00 intercalando eventos reais
// com lacunas livres, marcando conflitos e transições adjacentes entre contextos distintos (RF-CAL-01, RF-CAL-03, RF-CAL-04).
func buildDailyRows(day time.Time, allEvents []contracts.CalendarEvent, transitionMins int) []timelineRow {
	if transitionMins <= 0 {
		transitionMins = 15
	}
	d := normalizeDate(day)
	dayStart, dayEnd := dayBounds(d)
	dayEvents := eventsForDay(d, allEvents)

	if len(dayEvents) == 0 {
		rows := make([]timelineRow, 0, 13)
		for h := 8; h <= 20; h++ {
			st := time.Date(d.Year(), d.Month(), d.Day(), h, 0, 0, 0, d.Location())
			rows = append(rows, timelineRow{
				isSlot:    true,
				startTime: st,
				endTime:   st.Add(time.Hour),
			})
		}
		return rows
	}

	// Pré-computa conflitos de horário e transições adjacentes entre contextos distintos.
	conflicts := make([]bool, len(dayEvents))
	needsTrans := make([]bool, len(dayEvents))
	nextCtx := make([]string, len(dayEvents))
	transGap := time.Duration(transitionMins) * time.Minute

	for i := 0; i < len(dayEvents); i++ {
		if dayEvents[i].IsTransitionBuffer {
			continue
		}
		for j := i + 1; j < len(dayEvents); j++ {
			if dayEvents[j].IsTransitionBuffer {
				continue
			}
			if dayEvents[i].StartTime.Before(dayEvents[j].EndTime) && dayEvents[j].StartTime.Before(dayEvents[i].EndTime) {
				conflicts[i] = true
				conflicts[j] = true
			}
		}
		// Localiza o próximo evento não-transição que inicia após ou no término de dayEvents[i].
		c1 := normalizeContextCode(dayEvents[i].Context, false)
		for j := i + 1; j < len(dayEvents); j++ {
			if dayEvents[j].IsTransitionBuffer {
				continue
			}
			if dayEvents[j].StartTime.Before(dayEvents[i].EndTime) {
				continue
			}
			gap := dayEvents[j].StartTime.Sub(dayEvents[i].EndTime)
			if gap >= transGap {
				break
			}
			c2 := normalizeContextCode(dayEvents[j].Context, false)
			if c1 != c2 && !hasTransitionInRange(dayEvents, dayEvents[i].EndTime, dayEvents[j].StartTime, transGap) {
				needsTrans[i] = true
				nextCtx[i] = c2
			}
			break
		}
	}

	cursor := time.Date(d.Year(), d.Month(), d.Day(), 8, 0, 0, 0, d.Location())
	rows := make([]timelineRow, 0, len(dayEvents)+4)

	for i, ev := range dayEvents {
		evStart := ev.StartTime
		if evStart.Before(dayStart) {
			evStart = dayStart
		}
		if evStart.After(cursor) {
			rows = append(rows, timelineRow{
				isSlot:    true,
				startTime: cursor,
				endTime:   evStart,
			})
		}
		rows = append(rows, timelineRow{
			isSlot:          false,
			startTime:       ev.StartTime,
			endTime:         ev.EndTime,
			event:           ev,
			conflict:        conflicts[i],
			needsTransition: needsTrans[i],
			nextContext:     nextCtx[i],
		})
		evEnd := ev.EndTime
		if evEnd.After(dayEnd) {
			evEnd = dayEnd
		}
		if evEnd.After(cursor) {
			cursor = evEnd
		}
	}

	endOfWorkDay := time.Date(d.Year(), d.Month(), d.Day(), 20, 0, 0, 0, d.Location())
	if cursor.Before(endOfWorkDay) {
		rows = append(rows, timelineRow{
			isSlot:    true,
			startTime: cursor,
			endTime:   endOfWorkDay,
		})
	}

	return rows
}

// detectAdjacentContextDiff verifica se ev está colado (< transitionMins) a outro evento de
// contexto diferente sem uma margem de transição intermediária (RF-CAL-03).
func detectAdjacentContextDiff(ev contracts.CalendarEvent, dayEvents []contracts.CalendarEvent, transitionMins int) (bool, string) {
	if ev.IsTransitionBuffer {
		return false, ""
	}
	if transitionMins <= 0 {
		transitionMins = 15
	}
	transDur := time.Duration(transitionMins) * time.Minute
	evCtx := normalizeContextCode(ev.Context, false)

	for _, other := range dayEvents {
		if other.ID != 0 && ev.ID != 0 && other.ID == ev.ID {
			continue
		}
		if other.IsTransitionBuffer {
			continue
		}
		otherCtx := normalizeContextCode(other.Context, false)
		if otherCtx == evCtx {
			continue
		}
		// Evento anterior termina imediatamente antes ou próximo de ev.StartTime.
		if !other.EndTime.After(ev.StartTime) && ev.StartTime.Sub(other.EndTime) < transDur {
			if !hasTransitionInRange(dayEvents, other.EndTime, ev.StartTime, transDur) {
				return true, otherCtx
			}
		}
		// Evento seguinte inicia imediatamente após ou próximo de ev.EndTime.
		if !ev.EndTime.After(other.StartTime) && other.StartTime.Sub(ev.EndTime) < transDur {
			if !hasTransitionInRange(dayEvents, ev.EndTime, other.StartTime, transDur) {
				return true, otherCtx
			}
		}
	}
	return false, ""
}

// hasTransitionInRange informa se já existe um evento IsTransitionBuffer iniciando dentro de [start, end].
func hasTransitionInRange(events []contracts.CalendarEvent, start, end time.Time, _ time.Duration) bool {
	for _, ev := range events {
		if !ev.IsTransitionBuffer {
			continue
		}
		if !ev.StartTime.Before(start) && !ev.StartTime.After(end) {
			return true
		}
	}
	return false
}

// formatDurationCompact formata uma duração de forma concisa ("15m", "1h", "1h30m") para exibição na UI.
func formatDurationCompact(d time.Duration) string {
	if d <= 0 {
		return "0m"
	}
	mins := int(math.Round(d.Minutes()))
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	h := mins / 60
	m := mins % 60
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh%02dm", h, m)
}

// sanitizeRNF02 garante compatibilidade estrita com RNF-02 preservando ASCII imprimível, '\n', '\t' e
// Box-Drawing/Block Elements (U+2500..U+259F), transliterando acentos e símbolos comuns.
func sanitizeRNF02(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case (r >= 0x20 && r <= 0x7E) || r == '\n' || r == '\t':
			b.WriteRune(r)
		case r >= 0x2500 && r <= 0x259F:
			b.WriteRune(r)
		default:
			if ascii, ok := asciiTranslit[r]; ok {
				b.WriteString(ascii)
			} else {
				b.WriteByte(' ')
			}
		}
	}
	return b.String()
}

// asciiTranslit mapeia diacríticos e pontuações Unicode para ASCII seguro em TTYs (RNF-02).
var asciiTranslit = map[rune]string{
	'á': "a", 'à': "a", 'â': "a", 'ã': "a", 'ä': "a",
	'Á': "A", 'À': "A", 'Â': "A", 'Ã': "A", 'Ä': "A",
	'é': "e", 'è': "e", 'ê': "e", 'ë': "e",
	'É': "E", 'È': "E", 'Ê': "E", 'Ë': "E",
	'í': "i", 'ì': "i", 'î': "i", 'ï': "i",
	'Í': "I", 'Ì': "I", 'Î': "I", 'Ï': "I",
	'ó': "o", 'ò': "o", 'ô': "o", 'õ': "o", 'ö': "o",
	'Ó': "O", 'Ò': "O", 'Ô': "O", 'Õ': "O", 'Ö': "O",
	'ú': "u", 'ù': "u", 'û': "u", 'ü': "u",
	'Ú': "U", 'Ù': "U", 'Û': "U", 'Ü': "U",
	'ç': "c", 'Ç': "C",
	'ñ': "n", 'Ñ': "N",
	'—': "-", '–': "-", '•': "*", '…': "...",
}
