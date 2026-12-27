package main

import "bufio"

type promptLine struct {
	text string
	ok   bool
}

// Only approval prompts need to wait for both terminal input and host events.
// Keep any outstanding read for the next prompt if the host resolves it first.
type promptInput struct {
	scanner        *bufio.Scanner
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
