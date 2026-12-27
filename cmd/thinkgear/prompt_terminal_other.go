//go:build !unix

package main

import "io"

type promptTerminal struct{}

func openPromptTerminal(io.Reader, io.Writer) *promptTerminal { return nil }

func (t *promptTerminal) enterRaw() (func(), error) { return func() {}, nil }
