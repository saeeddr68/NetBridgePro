package multiplex

import (
	"errors"
	"unicode/utf8"

	"netbridgepro/internal/protocol"
)

const MaxMappingNameSize = 64

var ErrInvalidMapping = errors.New("invalid mapping name")

func validMapping(name string) bool {
	if len(name) == 0 ||
		len(name) > MaxMappingNameSize ||
		!utf8.ValidString(name) {
		return false
	}

	for _, c := range name {
		if c < 32 || c == 127 {
			return false
		}
	}

	return true
}

func OpenRequest(
	id uint32,
	mapping string,
) (protocol.Frame, error) {
	if id == 0 {
		return protocol.Frame{}, ErrInvalidStream
	}

	if !validMapping(mapping) {
		return protocol.Frame{}, ErrInvalidMapping
	}

	return protocol.Frame{
		Type:     protocol.TypeOpen,
		StreamID: id,
		Payload:  []byte(mapping),
	}, nil
}

func ParseOpenRequest(
	f protocol.Frame,
) (string, error) {
	if err := f.Validate(); err != nil {
		return "", err
	}

	if f.Type != protocol.TypeOpen {
		return "", ErrInvalidMuxFrame
	}

	mapping := string(f.Payload)

	if !validMapping(mapping) {
		return "", ErrInvalidMapping
	}

	return mapping, nil
}

func OpenAcknowledgement(
	id uint32,
) (protocol.Frame, error) {
	if id == 0 {
		return protocol.Frame{}, ErrInvalidStream
	}

	return protocol.Frame{
		Type:     protocol.TypeOpen,
		StreamID: id,
	}, nil
}

func (s *Stream) AcceptAcknowledgement(
	f protocol.Frame,
) error {
	if err := f.Validate(); err != nil {
		return err
	}

	if f.Type != protocol.TypeOpen ||
		f.StreamID != s.id ||
		len(f.Payload) != 0 {
		return ErrInvalidMuxFrame
	}

	return s.Activate()
}

func ResetFrame(
	id uint32,
) (protocol.Frame, error) {
	if id == 0 {
		return protocol.Frame{}, ErrInvalidStream
	}

	return protocol.Frame{
		Type:     protocol.TypeError,
		StreamID: id,
	}, nil
}
