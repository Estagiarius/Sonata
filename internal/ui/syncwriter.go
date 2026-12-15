package ui

import (
	"io"
	"os"
	"sync"
)

// SyncTTYOutput encapsula *os.File via ponteiro embutido para preservar Fd() e a
// interface term.File exigida pelo Bubble Tea na detecção de TTY e eventos
// SIGWINCH (RNF-04), protegendo Write e WriteString com mutex para evitar
// condições de corrida e corrupção de saída ANSI (RNF-05, RNF-07).
type SyncTTYOutput struct {
	// File aponta para o descritor de saída subjacente (ex.: os.Stdout).
	*os.File
	// mu serializa chamadas concorrentes de Write e WriteString sobre File.
	mu sync.Mutex
}

// NewSyncTTYOutput cria um SyncTTYOutput envolvendo f com mutex para escrita
// concorrente segura em terminais (RNF-05, RNF-07). Quando f é nil, retorna uma
// instância válida cujos métodos tratam a ausência de arquivo retornando os.ErrInvalid (RNF-06).
func NewSyncTTYOutput(f *os.File) *SyncTTYOutput {
	return &SyncTTYOutput{File: f}
}

// Fd retorna o descritor de arquivo do *os.File embutido para satisfazer
// term.File no Bubble Tea e permitir consulta de tamanho via SIGWINCH (RNF-04).
// Quando o receptor ou File é nil, devolve ^uintptr(0) sem panic (RNF-06).
func (s *SyncTTYOutput) Fd() uintptr {
	if s == nil || s.File == nil {
		return ^uintptr(0)
	}
	return s.File.Fd()
}

// Read delega a leitura para o *os.File embutido preservando io.ReadWriteCloser
// sem adquirir mu, evitando bloqueio mútuo com escritas concorrentes (RNF-05).
// Retorna os.ErrInvalid quando o receptor ou File é nil (RNF-06).
func (s *SyncTTYOutput) Read(p []byte) (int, error) {
	if s == nil || s.File == nil {
		return 0, os.ErrInvalid
	}
	return s.File.Read(p)
}

// Write grava p no *os.File embutido sob proteção de mu, impedindo
// entrelaçamento de escapes ANSI em chamadas simultâneas (RNF-05, RNF-07).
// Retorna os.ErrInvalid com segurança quando o receptor ou File é nil (RNF-06).
func (s *SyncTTYOutput) Write(p []byte) (int, error) {
	if s == nil {
		return 0, os.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.File == nil {
		return 0, os.ErrInvalid
	}
	return s.File.Write(p)
}

// WriteString grava str no *os.File embutido sob proteção de mu, mantendo a
// atomicidade de sequências ANSI em saídas de terminal (RNF-05, RNF-07).
// Retorna os.ErrInvalid com segurança quando o receptor ou File é nil (RNF-06).
func (s *SyncTTYOutput) WriteString(str string) (int, error) {
	if s == nil {
		return 0, os.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.File == nil {
		return 0, os.ErrInvalid
	}
	return s.File.WriteString(str)
}

// Close fecha o *os.File embutido completando a interface io.ReadWriteCloser /
// term.File (RNF-05). Retorna os.ErrInvalid quando o receptor ou File é nil (RNF-06).
func (s *SyncTTYOutput) Close() error {
	if s == nil || s.File == nil {
		return os.ErrInvalid
	}
	return s.File.Close()
}

// SyncWriter envolve um io.Writer genérico protegendo chamadas concorrentes a
// Write e WriteString com sync.Mutex para evitar data races e interleaving em
// buffers, pipes ou streams compartilhados (RNF-05, RNF-07).
type SyncWriter struct {
	// mu garante exclusão mútua nas operações de escrita sobre w.
	mu sync.Mutex
	// w é o escritor subjacente protegido por SyncWriter.
	w io.Writer
}

// NewSyncWriter constrói um SyncWriter sincronizado em torno do io.Writer w
// (RNF-05, RNF-07). Quando w é nil, operações de escrita retornam os.ErrInvalid (RNF-06).
func NewSyncWriter(w io.Writer) *SyncWriter {
	return &SyncWriter{w: w}
}

// Write grava p no io.Writer subjacente sob exclusão mútua, garantindo escrita
// thread-safe entre goroutines (RNF-05, RNF-07). Retorna os.ErrInvalid quando
// o receptor ou o writer interno é nil (RNF-06).
func (s *SyncWriter) Write(p []byte) (int, error) {
	if s == nil {
		return 0, os.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.w == nil {
		return 0, os.ErrInvalid
	}
	return s.w.Write(p)
}

// WriteString grava str no io.Writer subjacente sob exclusão mútua via
// io.WriteString (RNF-05, RNF-07). Retorna os.ErrInvalid quando o receptor ou o
// writer interno é nil (RNF-06).
func (s *SyncWriter) WriteString(str string) (int, error) {
	if s == nil {
		return 0, os.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.w == nil {
		return 0, os.ErrInvalid
	}
	return io.WriteString(s.w, str)
}
