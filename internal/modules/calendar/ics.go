package calendar

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
)

// ExportICS serializa uma lista de eventos de calendário para o formato iCalendar RFC 5545
// com ordenação determinística, extensão de contexto (X-TUI-CONTEXT), marcação de transição
// (X-TUI-TRANSITION) e dobramento de linhas em 75 octetos (RF-CAL-05).
func ExportICS(events []contracts.CalendarEvent) string {
	sorted := make([]contracts.CalendarEvent, len(events))
	copy(sorted, events)
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].StartTime.Equal(sorted[j].StartTime) {
			return sorted[i].StartTime.Before(sorted[j].StartTime)
		}
		if !sorted[i].EndTime.Equal(sorted[j].EndTime) {
			return sorted[i].EndTime.Before(sorted[j].EndTime)
		}
		return sorted[i].ID < sorted[j].ID
	})

	var lines []string
	lines = append(lines,
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//TUI Workspace//Calendar//PT",
		"CALSCALE:GREGORIAN",
	)

	for _, ev := range sorted {
		start := ev.StartTime
		if start.IsZero() {
			start = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		end := ev.EndTime
		if end.IsZero() || !end.After(start) {
			end = start.Add(time.Hour)
		}

		uid := strings.TrimSpace(ev.ICSUID)
		if uid == "" {
			uid = fallbackEventICSUID(ev, start)
		}

		summary := strings.TrimSpace(ev.Title)
		if summary == "" {
			summary = "Evento"
		}

		ctx := normalizeContextCode(ev.Context, ev.IsTransitionBuffer)

		lines = append(lines,
			"BEGIN:VEVENT",
			"UID:"+escapeICSText(uid),
			"DTSTAMP:"+start.UTC().Format("20060102T150405Z"),
			"DTSTART:"+start.UTC().Format("20060102T150405Z"),
			"DTEND:"+end.UTC().Format("20060102T150405Z"),
			"SUMMARY:"+escapeICSText(summary),
		)

		if ctx != "" {
			lines = append(lines,
				"CATEGORIES:"+escapeICSText(ctx),
				"X-TUI-CONTEXT:"+escapeICSText(ctx),
			)
		}
		if ev.IsTransitionBuffer {
			lines = append(lines, "X-TUI-TRANSITION:TRUE")
		}
		lines = append(lines, "END:VEVENT")
	}

	lines = append(lines, "END:VCALENDAR")

	var b strings.Builder
	for _, line := range lines {
		b.WriteString(foldICSLine(line))
		b.WriteString("\r\n")
	}
	return b.String()
}

// ParseICS decodifica um payload iCalendar RFC 5545 em registros contracts.CalendarEvent.
// Desdobra linhas continuadas, ignora subcomponentes aninhados (como VALARM), resolve
// DTSTART/DTEND/DURATION/TZID (inclusive parâmetros com aspas e VALUE=DATE) e preserva
// contexto e margem de transição (RF-CAL-05).
func ParseICS(data string) ([]contracts.CalendarEvent, error) {
	if strings.TrimSpace(data) == "" {
		return nil, errors.New("empty ics input")
	}

	unfolded := unfoldICSLines(data)
	var (
		hasBeginCal bool
		hasEndCal   bool
		inCal       bool
		inEvent     bool
		subDepth    int
		cur         contracts.CalendarEvent
		hasStart    bool
		hasEnd      bool
		startIsDate bool
		durVal      time.Duration
		hasDur      bool
		events      []contracts.CalendarEvent
	)

	for lineNum, rawLine := range unfolded {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}

		upper := strings.ToUpper(line)
		switch upper {
		case "BEGIN:VCALENDAR":
			hasBeginCal = true
			inCal = true
			continue
		case "END:VCALENDAR":
			if inEvent {
				return nil, fmt.Errorf("line %d: END:VCALENDAR before END:VEVENT", lineNum+1)
			}
			hasEndCal = true
			inCal = false
			continue
		}

		if !inCal {
			continue
		}

		if upper == "BEGIN:VEVENT" {
			if inEvent {
				return nil, fmt.Errorf("line %d: nested BEGIN:VEVENT", lineNum+1)
			}
			inEvent = true
			subDepth = 0
			cur = contracts.CalendarEvent{}
			hasStart = false
			hasEnd = false
			startIsDate = false
			durVal = 0
			hasDur = false
			continue
		}

		if upper == "END:VEVENT" {
			if !inEvent {
				return nil, fmt.Errorf("line %d: unexpected END:VEVENT", lineNum+1)
			}
			if !hasStart {
				return nil, fmt.Errorf("line %d: VEVENT missing DTSTART", lineNum+1)
			}
			if !hasEnd {
				if hasDur && durVal > 0 {
					cur.EndTime = cur.StartTime.Add(durVal)
				} else if startIsDate {
					// Eventos VALUE=DATE sem DTEND/DURATION duram exatamente 1 dia (RFC 5545 §3.6.1).
					cur.EndTime = cur.StartTime.AddDate(0, 0, 1)
				} else {
					cur.EndTime = cur.StartTime.Add(time.Hour)
				}
			}
			if strings.TrimSpace(cur.Title) == "" {
				cur.Title = "(Sem titulo)"
			}
			if cur.IsTransitionBuffer && strings.TrimSpace(cur.Context) == "" {
				cur.Context = "---"
			} else if strings.TrimSpace(cur.Context) == "" {
				cur.Context = contracts.CtxPESSOAL
			}
			events = append(events, cur)
			inEvent = false
			subDepth = 0
			continue
		}

		if !inEvent {
			continue
		}

		if strings.HasPrefix(upper, "BEGIN:") {
			subDepth++
			continue
		}
		if strings.HasPrefix(upper, "END:") {
			if subDepth > 0 {
				subDepth--
			}
			continue
		}
		if subDepth > 0 {
			continue
		}

		propPart, valPart, ok := splitICSContentLine(rawLine)
		if !ok {
			continue
		}

		propTokens := splitICSQuoted(propPart, ';')
		propName := strings.ToUpper(strings.TrimSpace(propTokens[0]))
		params := make(map[string]string)
		for _, tok := range propTokens[1:] {
			if eq := strings.IndexByte(tok, '='); eq > 0 {
				k := strings.ToUpper(strings.TrimSpace(tok[:eq]))
				v := strings.TrimSpace(tok[eq+1:])
				if len(v) >= 2 && strings.HasPrefix(v, "\"") && strings.HasSuffix(v, "\"") {
					v = v[1 : len(v)-1]
				}
				params[k] = v
			}
		}

		switch propName {
		case "UID":
			cur.ICSUID = unescapeICSText(strings.TrimSpace(valPart))
		case "SUMMARY":
			cur.Title = unescapeICSText(valPart)
		case "DTSTART":
			ts, dateOnly, err := parseICSDateTime(valPart, params)
			if err != nil {
				return nil, fmt.Errorf("line %d: invalid DTSTART %q: %w", lineNum+1, valPart, err)
			}
			cur.StartTime = ts
			startIsDate = dateOnly || strings.EqualFold(params["VALUE"], "DATE")
			hasStart = true
		case "DTEND":
			ts, _, err := parseICSDateTime(valPart, params)
			if err != nil {
				return nil, fmt.Errorf("line %d: invalid DTEND %q: %w", lineNum+1, valPart, err)
			}
			cur.EndTime = ts
			hasEnd = true
		case "DURATION":
			d, err := parseICSDuration(valPart)
			if err == nil && d > 0 {
				durVal = d
				hasDur = true
			}
		case "X-TUI-CONTEXT":
			cur.Context = normalizeContextCode(unescapeICSText(valPart), cur.IsTransitionBuffer)
		case "CATEGORIES":
			if cur.Context == "" {
				first := strings.Split(unescapeICSText(valPart), ",")[0]
				if mapped := mapOptionalContext(first); mapped != "" {
					cur.Context = mapped
				}
			}
		case "X-TUI-TRANSITION":
			v := strings.ToUpper(strings.TrimSpace(valPart))
			if v == "TRUE" || v == "1" || v == "YES" {
				cur.IsTransitionBuffer = true
				if cur.Context == "" {
					cur.Context = "---"
				}
			}
		}
	}

	if !hasBeginCal || !hasEndCal {
		return nil, errors.New("invalid ics: missing BEGIN:VCALENDAR or END:VCALENDAR")
	}
	if inEvent {
		return nil, errors.New("invalid ics: unclosed VEVENT")
	}

	return events, nil
}

// unfoldICSLines junta linhas dobradas iniciadas por espaço ou tabulação conforme RFC 5545 (RF-CAL-05).
func unfoldICSLines(data string) []string {
	normalized := strings.ReplaceAll(data, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	rawLines := strings.Split(normalized, "\n")

	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if len(out) > 0 && len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
			out[len(out)-1] += line[1:]
		} else {
			out = append(out, line)
		}
	}
	return out
}

// foldICSLine quebra linhas que excedem 75 octetos inserindo CRLF + espaço sem dividir runas UTF-8 (RF-CAL-05).
func foldICSLine(line string) string {
	const maxOctets = 75
	if len(line) <= maxOctets {
		return line
	}
	var b strings.Builder
	curOctets := 0
	firstLine := true
	for len(line) > 0 {
		r, size := utf8.DecodeRuneInString(line)
		limit := maxOctets
		if !firstLine {
			limit = maxOctets - 1
		}
		if curOctets+size > limit && curOctets > 0 {
			b.WriteString("\r\n ")
			curOctets = 0
			firstLine = false
		}
		b.WriteRune(r)
		curOctets += size
		line = line[size:]
	}
	return b.String()
}

// escapeICSText aplica o escape RFC 5545 para barras, ponto e vírgula, vírgula e quebras de linha.
func escapeICSText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, ";", `\;`)
	s = strings.ReplaceAll(s, ",", `\,`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	return s
}

// unescapeICSText reverte sequências escapadas (\n, \\, \;, \,) presentes em valores de propriedades .ics.
func unescapeICSText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n', 'N':
				b.WriteByte('\n')
			case '\\', ';', ',':
				b.WriteByte(s[i+1])
			default:
				b.WriteByte(s[i+1])
			}
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// parseICSDateTime interpreta datas/horas RFC 5545 em UTC ('Z'), hora local ou com parâmetro TZID (RF-CAL-05).
func parseICSDateTime(raw string, params map[string]string) (time.Time, bool, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return time.Time{}, false, errors.New("empty datetime")
	}

	loc := time.Local
	if tz := params["TZID"]; tz != "" {
		if loaded, err := time.LoadLocation(tz); err == nil {
			loc = loaded
		}
	}

	if strings.HasSuffix(v, "Z") && len(v) == 16 {
		t, err := time.Parse("20060102T150405Z", v)
		if err != nil {
			return time.Time{}, false, err
		}
		return t.In(time.Local), false, nil
	}
	if len(v) == 15 && strings.ContainsRune(v, 'T') {
		t, err := time.ParseInLocation("20060102T150405", v, loc)
		if err != nil {
			return time.Time{}, false, err
		}
		return t.In(time.Local), false, nil
	}
	if len(v) == 8 {
		t, err := time.ParseInLocation("20060102", v, loc)
		if err != nil {
			return time.Time{}, false, err
		}
		return t.In(time.Local), true, nil
	}
	return time.Time{}, false, fmt.Errorf("unsupported datetime format %q", v)
}

// parseICSDuration converte strings de duração ISO 8601 / RFC 5545 (ex.: PT45M, +PT45M, P1DT2H) em time.Duration (RF-CAL-05).
func parseICSDuration(raw string) (time.Duration, error) {
	v := strings.ToUpper(strings.TrimSpace(raw))
	v = strings.TrimPrefix(v, "+")
	if !strings.HasPrefix(v, "P") {
		return 0, errors.New("invalid duration")
	}
	v = v[1:]
	var total time.Duration
	inTime := false
	numStart := -1
	for i := 0; i < len(v); i++ {
		ch := v[i]
		if ch == 'T' {
			inTime = true
			numStart = -1
			continue
		}
		if ch >= '0' && ch <= '9' {
			if numStart < 0 {
				numStart = i
			}
			continue
		}
		if numStart < 0 {
			return 0, errors.New("invalid duration number")
		}
		n, err := strconv.Atoi(v[numStart:i])
		if err != nil {
			return 0, err
		}
		numStart = -1
		switch ch {
		case 'W':
			total += time.Duration(n) * 7 * 24 * time.Hour
		case 'D':
			total += time.Duration(n) * 24 * time.Hour
		case 'H':
			if !inTime {
				return 0, errors.New("H before T")
			}
			total += time.Duration(n) * time.Hour
		case 'M':
			if !inTime {
				return 0, errors.New("M before T")
			}
			total += time.Duration(n) * time.Minute
		case 'S':
			if !inTime {
				return 0, errors.New("S before T")
			}
			total += time.Duration(n) * time.Second
		default:
			return 0, fmt.Errorf("unexpected unit %c", ch)
		}
	}
	return total, nil
}

// exportICSCmd gera um tea.Cmd assíncrono que coleta os eventos do mês, garante ICSUID
// persistido para evitar duplicações em reimportações, serializa via ExportICS
// e grava o arquivo agenda-YYYY-MM.ics em exportDir sem travar a UI (RF-CAL-05, RNF-05).
func exportICSCmd(store contracts.CalendarStore, fallbackEvents []contracts.CalendarEvent, exportDir string, date time.Time) tea.Cmd {
	fallbackCopy := append([]contracts.CalendarEvent(nil), fallbackEvents...)
	return func() tea.Msg {
		monthStart := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, date.Location())
		monthEnd := monthStart.AddDate(0, 1, 0)

		var events []contracts.CalendarEvent
		if store != nil {
			listed, err := store.ListEventsBetween(monthStart, monthEnd)
			if err != nil {
				return calendarErrMsg{err: fmt.Errorf("listar eventos para exportar: %w", err)}
			}
			for i := range listed {
				if strings.TrimSpace(listed[i].ICSUID) == "" {
					listed[i].ICSUID = fallbackEventICSUID(listed[i], listed[i].StartTime)
					_ = store.UpdateEvent(listed[i])
				}
			}
			events = listed
		} else {
			for _, ev := range fallbackCopy {
				end := ev.EndTime
				if end.IsZero() {
					end = ev.StartTime
				}
				instantInMonth := end.Equal(ev.StartTime) && !ev.StartTime.Before(monthStart) && ev.StartTime.Before(monthEnd)
				overlapsMonth := end.After(monthStart) && ev.StartTime.Before(monthEnd)
				if instantInMonth || overlapsMonth {
					if strings.TrimSpace(ev.ICSUID) == "" {
						ev.ICSUID = fallbackEventICSUID(ev, ev.StartTime)
					}
					events = append(events, ev)
				}
			}
		}

		dir := strings.TrimSpace(exportDir)
		if dir == "" {
			dir = os.TempDir()
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return calendarErrMsg{err: fmt.Errorf("criar diretorio .ics: %w", err)}
		}

		fileName := fmt.Sprintf("agenda-%s.ics", date.Format("2006-01"))
		outPath := filepath.Join(dir, fileName)
		payload := ExportICS(events)
		if err := os.WriteFile(outPath, []byte(payload), 0o644); err != nil {
			return calendarErrMsg{err: fmt.Errorf("gravar .ics: %w", err)}
		}

		return icsExportedMsg{
			path:  outPath,
			count: len(events),
		}
	}
}

// importICSCmd lê e interpreta assincronamente um arquivo .ics via ParseICS, realizando upsert
// por ICSUID (FindByICSUID/UpdateEvent) para evitar duplicidades na CalendarStore (RF-CAL-05, RNF-05).
func importICSCmd(store contracts.CalendarStore, path string) tea.Cmd {
	return func() tea.Msg {
		cleanPath := strings.TrimSpace(path)
		if cleanPath == "" {
			return calendarErrMsg{err: errors.New("caminho do arquivo .ics vazio")}
		}

		raw, err := os.ReadFile(cleanPath)
		if err != nil {
			return calendarErrMsg{err: fmt.Errorf("ler .ics: %w", err)}
		}

		parsed, err := ParseICS(string(raw))
		if err != nil {
			return calendarErrMsg{err: fmt.Errorf("parsear .ics: %w", err)}
		}

		if store == nil {
			return icsImportedMsg{
				path:     cleanPath,
				events:   parsed,
				imported: len(parsed),
			}
		}

		createdCount := 0
		updatedCount := 0
		for _, ev := range parsed {
			if strings.TrimSpace(ev.ICSUID) != "" {
				existing, err := store.FindByICSUID(ev.ICSUID)
				if err != nil {
					return calendarErrMsg{err: fmt.Errorf("buscar UID %s: %w", ev.ICSUID, err)}
				}
				if existing != nil {
					ev.ID = existing.ID
					if ev.LinkedTaskID == nil {
						ev.LinkedTaskID = existing.LinkedTaskID
					}
					if err := store.UpdateEvent(ev); err != nil {
						return calendarErrMsg{err: fmt.Errorf("atualizar evento .ics: %w", err)}
					}
					updatedCount++
					continue
				}
			}

			if _, err := store.CreateEvent(ev); err != nil {
				return calendarErrMsg{err: fmt.Errorf("criar evento .ics: %w", err)}
			}
			createdCount++
		}

		return icsImportedMsg{
			path:     cleanPath,
			imported: createdCount,
			updated:  updatedCount,
		}
	}
}

// fallbackEventICSUID gera um UID iCalendar estável independente da posição na lista,
// permitindo idempotência em reimportações mesmo após novos eventos no mês (RF-CAL-05).
func fallbackEventICSUID(ev contracts.CalendarEvent, start time.Time) string {
	if start.IsZero() {
		start = ev.StartTime
	}
	if start.IsZero() {
		start = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	var h uint32 = 2166136261
	for _, s := range []string{ev.Title, ev.Context, start.UTC().Format(time.RFC3339Nano), ev.EndTime.UTC().Format(time.RFC3339Nano)} {
		for i := 0; i < len(s); i++ {
			h ^= uint32(s[i])
			h *= 16777619
		}
		h ^= 0xff
		h *= 16777619
	}
	if ev.ID > 0 {
		return fmt.Sprintf("tui-ws-%d-%08x-%s@local", ev.ID, h, start.UTC().Format("20060102T150405Z"))
	}
	return fmt.Sprintf("tui-ws-mem-%08x-%s@local", h, start.UTC().Format("20060102T150405Z"))
}

// splitICSContentLine divide uma linha RFC 5545 em nome+parâmetros e valor usando o
// primeiro ':' fora de aspas duplas (evitando quebrar URLs ou TZIDs entre aspas).
func splitICSContentLine(rawLine string) (string, string, bool) {
	inQuotes := false
	for i := 0; i < len(rawLine); i++ {
		switch rawLine[i] {
		case '"':
			inQuotes = !inQuotes
		case ':':
			if !inQuotes {
				return rawLine[:i], rawLine[i+1:], true
			}
		}
	}
	return "", "", false
}

// splitICSQuoted separa uma string pelo delimitador sep ignorando ocorrências dentro de aspas duplas.
func splitICSQuoted(s string, sep byte) []string {
	var parts []string
	inQuotes := false
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQuotes = !inQuotes
		case sep:
			if !inQuotes {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}
