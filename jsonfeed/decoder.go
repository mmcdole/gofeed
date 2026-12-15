package jsonfeed

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// decoder tracks nesting for token reads, skipped values and raw values.
type decoder struct {
	src   *json.Decoder
	depth int
	limit int
}

func newDecoder(data []byte, limit int) *decoder {
	// Classic encoding/json does not bound nesting when reading tokens.
	const maxDepth = 10_000
	if limit == 0 || limit > maxDepth {
		limit = maxDepth
	}
	return &decoder{src: numberDecoder(data), limit: limit}
}

func numberDecoder(data []byte) *json.Decoder {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec
}

func (dec *decoder) more() bool {
	return dec.src.More()
}

// nextToken reads the next expected JSON token, translating premature io.EOF
// (such as EOF right after ':' or ',') to io.ErrUnexpectedEOF.
func (dec *decoder) nextToken() (json.Token, error) {
	tok, err := dec.src.Token()
	if err == io.EOF {
		return nil, io.ErrUnexpectedEOF
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, err
	}
	switch delim {
	case '{', '[':
		dec.depth++
		if dec.depth > dec.limit {
			return nil, ErrMaxDepthExceeded
		}
	case '}', ']':
		dec.depth--
	}
	return tok, err
}

func (dec *decoder) expectDelim(want rune) error {
	tok, err := dec.nextToken()
	if err != nil {
		return err
	}
	if tok != json.Delim(want) {
		return fmt.Errorf("jsonfeed: expected %q, got %v", want, tok)
	}
	return nil
}

func (dec *decoder) expectEOF() error {
	if _, err := dec.src.Token(); err != io.EOF {
		if err == nil {
			return errors.New("jsonfeed: trailing data after JSON value")
		}
		return err
	}
	return nil
}

func (dec *decoder) skipValue() error {
	tok, err := dec.nextToken()
	if err != nil {
		return err
	}
	return dec.skipRemainder(tok)
}

func (dec *decoder) skipRemainder(tok json.Token) error {
	if tok != json.Delim('{') && tok != json.Delim('[') {
		return nil
	}

	start := dec.depth
	for dec.depth >= start {
		if _, err := dec.nextToken(); err != nil {
			return err
		}
	}
	return nil
}

func (dec *decoder) readRaw() (json.RawMessage, error) {
	var raw json.RawMessage
	if err := dec.src.Decode(&raw); err != nil {
		if err == io.EOF {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	if err := dec.checkRawDepth(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// Decode has already validated the raw JSON. Count containers outside
// strings without allocating a second token stream.
func (dec *decoder) checkRawDepth(raw json.RawMessage) error {
	remaining := dec.limit - dec.depth
	// Every open container needs a delimiter. Those in strings only inflate the bound.
	if bytes.Count(raw, []byte("{"))+bytes.Count(raw, []byte("[")) <= remaining {
		return nil
	}
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '"':
			for i++; i < len(raw) && raw[i] != '"'; i++ {
				if raw[i] == '\\' {
					i++
				}
			}
		case '{', '[':
			remaining--
			if remaining < 0 {
				return ErrMaxDepthExceeded
			}
		case '}', ']':
			remaining++
		}
	}
	return nil
}
