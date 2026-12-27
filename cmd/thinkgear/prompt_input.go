package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const maxPromptBytes = 512 << 10

var errPromptTooLarge = errors.New("prompt exceeds the 512 KiB input limit")

type lineScanner interface {
	Scan() bool
	Text() string
	Err() error
}

type readerScanner struct {
	reader *bufio.Reader
	limit  int
	text   string
	err    error
}

func newReaderScanner(reader *bufio.Reader, limit int) *readerScanner {
	return &readerScanner{reader: reader, limit: limit}
}

func (s *readerScanner) Scan() bool {
	s.text = ""
	if s.err != nil {
		return false
	}
	var line bytes.Buffer
	oversized := false
	for {
		chunk, isPrefix, err := s.reader.ReadLine()
		if len(chunk) > 0 && !oversized {
			if line.Len()+len(chunk) > s.limit {
				oversized = true
			} else {
				line.Write(chunk)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				if line.Len() > 0 && !oversized {
					s.text = line.String()
					return true
				}
				if oversized {
					s.err = errPromptTooLarge
				}
				return false
			}
			s.err = err
			return false
		}
		if !isPrefix {
			if oversized {
				s.err = errPromptTooLarge
				return false
			}
			s.text = line.String()
			return true
		}
	}
}

func (s *readerScanner) Text() string { return s.text }
func (s *readerScanner) Err() error   { return s.err }

type promptLine struct {
	text      string
	ok        bool
	multiline bool
}

// Only approval prompts need to wait for both terminal input and host events.
// Keep any outstanding read for the next prompt if the host resolves it first.
type promptInput struct {
	scanner        lineScanner
	reader         *bufio.Reader
	terminal       *promptTerminal
	out            io.Writer
	pending        chan promptLine
	discardPending bool
}

func (in *promptInput) scan() promptLine {
	if !in.scanner.Scan() {
		return promptLine{}
	}
	return promptLine{text: in.scanner.Text(), ok: true}
}

func (in *promptInput) read() promptLine {
	if in.pending == nil {
		return in.scan()
	}
	line := <-in.pending
	in.pending = nil
	if in.discardPending {
		in.discardPending = false
		return promptLine{ok: line.ok}
	}
	return line
}

func (in *promptInput) request() <-chan promptLine {
	if in.pending == nil {
		pending := make(chan promptLine, 1)
		in.pending = pending
		go func() { pending <- in.scan() }()
	}
	return in.pending
}

func (in *promptInput) readPrompt(label string, out io.Writer) (promptLine, error) {
	for {
		if _, err := fmt.Fprint(out, label); err != nil {
			return promptLine{}, err
		}
		var line promptLine
		var restore func()
		if in.terminal != nil && in.reader != nil && in.pending == nil {
			var err error
			restore, err = in.terminal.enterRaw()
			if err == nil {
				var canceled bool
				line, canceled, err = readInteractivePrompt(in.reader, out, maxPromptBytes)
				if errors.Is(err, errPromptTooLarge) {
					restore()
					if _, writeErr := fmt.Fprintln(out, "Prompt exceeds the 512 KiB input limit."); writeErr != nil {
						return promptLine{}, writeErr
					}
					continue
				}
				if err != nil {
					restore()
					return promptLine{}, errors.New("could not read prompt input")
				}
				if canceled {
					restore()
					continue
				}
			} else {
				line = in.read()
			}
		} else {
			line = in.read()
		}
		if !line.ok {
			if restore != nil {
				restore()
			}
			if in.scanner != nil && in.scanner.Err() != nil {
				return promptLine{}, errors.New("could not read prompt input")
			}
			return promptLine{}, nil
		}
		if !line.multiline && strings.EqualFold(strings.TrimSpace(line.text), "/multiline") {
			var collected string
			var ok bool
			var err error
			if restore != nil {
				collected, ok, err = readInteractiveMultiline(in.reader, out, maxPromptBytes)
				restore()
			} else {
				collected, ok, err = in.readMultiline(out)
			}
			if err != nil {
				return promptLine{}, err
			}
			if !ok {
				return promptLine{}, nil
			}
			if strings.TrimSpace(collected) == "" {
				continue
			}
			return promptLine{text: collected, ok: true, multiline: true}, nil
		}
		if restore != nil {
			restore()
		}
		return line, nil
	}
}

func readInteractiveMultiline(r *bufio.Reader, out io.Writer, limit int) (string, bool, error) {
	if _, err := fmt.Fprintln(out, "Multiline mode. Enter /send or /end on its own line to submit, or /cancel to discard."); err != nil {
		return "", false, err
	}
	var lines []string
	var current []byte
	total := 0
	inPaste := false
	oversized := false
	sawCR := false
	col := 0

	appendBytes := func(data []byte) {
		if oversized {
			// Retain enough of the current line to recognize /send, /end or /cancel.
			if len(current)+len(data) <= 32 {
				current = append(current, data...)
			}
			_, _ = out.Write(data)
			return
		}
		extra := len(data)
		if len(current) == 0 && len(lines) > 0 {
			extra++
		}
		if total+len(current)+extra > limit {
			oversized = true
			lines = nil
			current = nil
			_, _ = out.Write(data)
			return
		}
		current = append(current, data...)
		_, _ = out.Write(data)
	}

	commitLine := func() (done bool, result string, ok bool, err error) {
		_, _ = io.WriteString(out, "\n")
		col = 0
		line := string(current)
		current = current[:0]
		if !inPaste {
			switch strings.ToLower(strings.TrimSpace(line)) {
			case "/send", "/end":
				if oversized {
					if _, err := fmt.Fprintln(out, "Multiline prompt exceeds the 512 KiB input limit."); err != nil {
						return true, "", false, err
					}
					return true, "", true, nil
				}
				joined := strings.Join(lines, "\n")
				if strings.TrimSpace(joined) == "" {
					if _, err := fmt.Fprintln(out, "Empty multiline prompt discarded."); err != nil {
						return true, "", false, err
					}
					return true, "", true, nil
				}
				return true, joined, true, nil
			case "/cancel":
				if _, err := fmt.Fprintln(out, "Multiline prompt discarded."); err != nil {
					return true, "", false, err
				}
				return true, "", true, nil
			}
		}
		if !oversized {
			added := len(line)
			if len(lines) > 0 {
				added++
			}
			if total+added > limit {
				oversized = true
				lines = nil
			} else {
				total += added
				lines = append(lines, line)
			}
		}
		return false, "", false, nil
	}

	for {
		b, err := r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return "", false, nil
			}
			return "", false, errors.New("could not read prompt input")
		}
		if b == 0x1b {
			sawCR = false
			kind, seqErr := readEscapeSequence(r)
			if seqErr != nil && !errors.Is(seqErr, io.EOF) {
				return "", false, errors.New("could not read prompt input")
			}
			switch kind {
			case escPasteStart:
				inPaste = true
			case escPasteEnd:
				inPaste = false
			case escNewline:
				if !inPaste {
					if done, result, ok, err := commitLine(); done {
						return result, ok, err
					}
				}
			}
			continue
		}

		if inPaste {
			switch b {
			case '\r':
				sawCR = true
				if done, result, ok, err := commitLine(); done {
					return result, ok, err
				}
			case '\n':
				if sawCR {
					sawCR = false
					continue
				}
				if done, result, ok, err := commitLine(); done {
					return result, ok, err
				}
			case '\t':
				sawCR = false
				appendBytes([]byte{'\t'})
				col++
			default:
				sawCR = false
				if b < 0x20 || b == 0x7f {
					continue
				}
				runeBytes, ok := readUTF8Bytes(r, b)
				if !ok {
					continue
				}
				appendBytes(runeBytes)
				col++
			}
			continue
		}

		switch b {
		case '\r':
			sawCR = true
			if done, result, ok, err := commitLine(); done {
				return result, ok, err
			}
		case '\n':
			if sawCR {
				sawCR = false
				continue
			}
			if done, result, ok, err := commitLine(); done {
				return result, ok, err
			}
		case 0x03: // Ctrl+C
			sawCR = false
			if _, err := io.WriteString(out, "^C\nMultiline prompt discarded.\n"); err != nil {
				return "", false, err
			}
			return "", true, nil
		case 0x04: // Ctrl+D
			sawCR = false
			if len(current) == 0 {
				_, _ = io.WriteString(out, "\n")
				return "", false, nil
			}
		case 0x7f, 0x08: // Backspace / Ctrl+H
			sawCR = false
			if col > 0 && len(current) > 0 {
				_, size := utf8.DecodeLastRune(current)
				current = current[:len(current)-size]
				col--
				_, _ = io.WriteString(out, "\b \b")
			}
		case 0x15: // Ctrl+U
			sawCR = false
			if col > 0 {
				current = current[:0]
				_, _ = io.WriteString(out, strings.Repeat("\b \b", col))
				col = 0
			}
		case '\t':
			sawCR = false
			appendBytes([]byte{'\t'})
			col++
		default:
			sawCR = false
			if b < 0x20 {
				continue
			}
			runeBytes, ok := readUTF8Bytes(r, b)
			if !ok {
				continue
			}
			appendBytes(runeBytes)
			col++
		}
	}
}

func (in *promptInput) readMultiline(out io.Writer) (string, bool, error) {
	if _, err := fmt.Fprintln(out, "Multiline mode. Enter /send or /end on its own line to submit, or /cancel to discard."); err != nil {
		return "", false, err
	}
	var lines []string
	total := 0
	oversized := false
	for {
		line := in.read()
		if !line.ok {
			if in.scanner != nil && in.scanner.Err() != nil {
				return "", false, errors.New("could not read prompt input")
			}
			return "", false, nil
		}
		trimmed := strings.TrimSpace(line.text)
		switch strings.ToLower(trimmed) {
		case "/send", "/end":
			if oversized {
				if _, err := fmt.Fprintln(out, "Multiline prompt exceeds the 512 KiB input limit."); err != nil {
					return "", false, err
				}
				return "", true, nil
			}
			joined := strings.Join(lines, "\n")
			if strings.TrimSpace(joined) == "" {
				if _, err := fmt.Fprintln(out, "Empty multiline prompt discarded."); err != nil {
					return "", false, err
				}
				return "", true, nil
			}
			return joined, true, nil
		case "/cancel":
			if _, err := fmt.Fprintln(out, "Multiline prompt discarded."); err != nil {
				return "", false, err
			}
			return "", true, nil
		}
		if !oversized {
			added := len(line.text)
			if len(lines) > 0 {
				added++
			}
			if total+added > maxPromptBytes {
				oversized = true
				lines = nil
			} else {
				total += added
				lines = append(lines, line.text)
			}
		}
	}
}

func readInteractivePrompt(r *bufio.Reader, out io.Writer, limit int) (promptLine, bool, error) {
	var buf []byte
	inPaste := false
	oversized := false
	sawCR := false
	col := 0

	appendBytes := func(data []byte, echo bool) {
		if oversized || len(buf)+len(data) > limit {
			oversized = true
			return
		}
		buf = append(buf, data...)
		if echo {
			_, _ = out.Write(data)
		}
	}
	appendNewline := func() {
		col = 0
		if oversized || len(buf)+1 > limit {
			oversized = true
			return
		}
		buf = append(buf, '\n')
		_, _ = io.WriteString(out, "\n")
	}

	for {
		b, err := r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				if len(buf) > 0 && !oversized && !inPaste {
					return promptLine{text: string(buf), ok: true, multiline: bytes.IndexByte(buf, '\n') >= 0}, false, nil
				}
				if oversized {
					return promptLine{}, false, errPromptTooLarge
				}
				return promptLine{ok: false}, false, nil
			}
			return promptLine{}, false, err
		}

		if b == 0x1b {
			sawCR = false
			kind, seqErr := readEscapeSequence(r)
			if seqErr != nil && !errors.Is(seqErr, io.EOF) {
				return promptLine{}, false, seqErr
			}
			switch kind {
			case escPasteStart:
				inPaste = true
			case escPasteEnd:
				inPaste = false
			case escNewline:
				if !inPaste {
					appendNewline()
				}
			}
			continue
		}

		if inPaste {
			switch b {
			case '\r':
				sawCR = true
				appendNewline()
			case '\n':
				if sawCR {
					sawCR = false
					continue
				}
				appendNewline()
			case '\t':
				sawCR = false
				appendBytes([]byte{'\t'}, true)
				col++
			default:
				sawCR = false
				if b < 0x20 || b == 0x7f {
					continue
				}
				runeBytes, ok := readUTF8Bytes(r, b)
				if !ok {
					continue
				}
				appendBytes(runeBytes, true)
				col++
			}
			continue
		}

		switch b {
		case '\r':
			_, _ = io.WriteString(out, "\n")
			if oversized {
				return promptLine{}, false, errPromptTooLarge
			}
			text := string(buf)
			return promptLine{text: text, ok: true, multiline: strings.Contains(text, "\n")}, false, nil
		case '\n':
			appendNewline()
		case 0x03: // Ctrl+C
			_, _ = io.WriteString(out, "^C\n")
			return promptLine{}, true, nil
		case 0x04: // Ctrl+D
			if len(buf) == 0 && !oversized {
				_, _ = io.WriteString(out, "\n")
				return promptLine{ok: false}, false, nil
			}
		case 0x7f, 0x08: // Backspace / Ctrl+H
			if !oversized && col > 0 && len(buf) > 0 && buf[len(buf)-1] != '\n' {
				_, size := utf8.DecodeLastRune(buf)
				buf = buf[:len(buf)-size]
				col--
				_, _ = io.WriteString(out, "\b \b")
			}
		case 0x15: // Ctrl+U
			if !oversized && col > 0 {
				cut := bytes.LastIndexByte(buf, '\n') + 1
				buf = buf[:cut]
				_, _ = io.WriteString(out, strings.Repeat("\b \b", col))
				col = 0
			}
		case '\t':
			appendBytes([]byte{'\t'}, true)
			col++
		default:
			if b < 0x20 {
				continue
			}
			runeBytes, ok := readUTF8Bytes(r, b)
			if !ok {
				continue
			}
			appendBytes(runeBytes, true)
			col++
		}
	}
}

type escapeKind uint8

const (
	escIgnore escapeKind = iota
	escPasteStart
	escPasteEnd
	escNewline
)

func readEscapeSequence(r *bufio.Reader) (escapeKind, error) {
	next, err := r.ReadByte()
	if err != nil {
		return escIgnore, err
	}
	if next == '\r' || next == '\n' {
		return escNewline, nil
	}
	if next != '[' {
		return escIgnore, nil
	}
	var seq [32]byte
	n := 0
	for n < len(seq) {
		b, err := r.ReadByte()
		if err != nil {
			return escIgnore, err
		}
		seq[n] = b
		n++
		if b >= 0x40 && b <= 0x7e {
			break
		}
	}
	switch string(seq[:n]) {
	case "200~":
		return escPasteStart, nil
	case "201~":
		return escPasteEnd, nil
	case "13;2u", "13;2:1u", "13;2:2u", "27;2;13~", "13;5u", "27;5;13~":
		return escNewline, nil
	default:
		return escIgnore, nil
	}
}

func readUTF8Bytes(r *bufio.Reader, first byte) ([]byte, bool) {
	if first < utf8.RuneSelf {
		return []byte{first}, true
	}
	var size int
	switch {
	case first&0xe0 == 0xc0:
		size = 2
	case first&0xf0 == 0xe0:
		size = 3
	case first&0xf8 == 0xf0:
		size = 4
	default:
		return nil, false
	}
	var raw [4]byte
	raw[0] = first
	for i := 1; i < size; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return nil, false
		}
		if b&0xc0 != 0x80 {
			_ = r.UnreadByte()
			return nil, false
		}
		raw[i] = b
	}
	if !utf8.Valid(raw[:size]) {
		return nil, false
	}
	return raw[:size], true
}
