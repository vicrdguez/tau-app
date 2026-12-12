package client

import (
	"bufio"
	"bytes"
	"io"
)

type sseEvent struct {
	heartbeat bool
	data      []byte
}

type sseReader struct {
	input   *bufio.Reader
	line    []byte
	data    []byte
	hasData bool
	skipLF  bool
}

func newSSEReader(r io.Reader) *sseReader {
	return &sseReader{input: bufio.NewReader(r)}
}

// next reads through arbitrary byte splits, including CRLF and UTF-8 splits.
// Only a blank line dispatches data; EOF never completes a partial frame.
func (p *sseReader) next() (sseEvent, error) {
	for {
		b, err := p.input.ReadByte()
		if err != nil {
			return sseEvent{}, err
		}
		skip := p.skipLF && b == '\n'
		p.skipLF = b == '\r'
		if skip {
			continue
		}
		if b != '\r' && b != '\n' {
			p.line = append(p.line, b)
			continue
		}

		line := p.line
		p.line = p.line[:0]
		if len(line) == 0 {
			if !p.hasData {
				continue
			}
			data := p.data
			p.data, p.line, p.hasData = nil, nil, false
			return sseEvent{data: data}, nil
		}
		if line[0] == ':' {
			return sseEvent{heartbeat: true}, nil
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		if bytes.Equal(field, []byte("data")) {
			if p.hasData {
				p.data = append(p.data, '\n')
			}
			p.data = append(p.data, bytes.TrimPrefix(value, []byte(" "))...)
			p.hasData = true
		}
	}
}
