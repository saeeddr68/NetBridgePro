package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	Magic          = "NBP1"
	Version        = 1
	HeaderSize     = 16
	MaxPayloadSize = 64 * 1024
)

type FrameType uint8

const (
	TypeHello FrameType = iota + 1
	TypeAuth
	TypeOpen
	TypeData
	TypeClose
	TypePing
	TypePong
	TypeError
	TypeWindowUpdate
	TypeGoAway
)

var (
	ErrInvalidMagic   = errors.New("invalid protocol magic")
	ErrInvalidVersion = errors.New("unsupported protocol version")
	ErrInvalidType    = errors.New("invalid frame type")
	ErrPayloadTooBig  = errors.New("payload exceeds limit")
	ErrInvalidFlags   = errors.New("unsupported frame flags")
	ErrInvalidStream  = errors.New("invalid stream identifier")
)

type Frame struct {
	Type     FrameType
	Flags    uint16
	StreamID uint32
	Payload  []byte
}

func (t FrameType) Valid() bool {
	return t >= TypeHello && t <= TypeGoAway
}

func (f Frame) Validate() error {
	if !f.Type.Valid() {
		return ErrInvalidType
	}

	if f.Flags != 0 {
		return ErrInvalidFlags
	}

	if len(f.Payload) > MaxPayloadSize {
		return ErrPayloadTooBig
	}

	switch f.Type {
	case TypeOpen, TypeData, TypeClose, TypeWindowUpdate:
		if f.StreamID == 0 {
			return ErrInvalidStream
		}

	case TypeHello, TypeAuth, TypePing, TypePong, TypeGoAway:
		if f.StreamID != 0 {
			return ErrInvalidStream
		}
	}

	return nil
}

func WriteFrame(w io.Writer, f Frame) error {
	if err := f.Validate(); err != nil {
		return err
	}

	var header [HeaderSize]byte

	copy(header[0:4], Magic)
	header[4] = Version
	header[5] = byte(f.Type)

	binary.BigEndian.PutUint16(header[6:8], f.Flags)
	binary.BigEndian.PutUint32(header[8:12], f.StreamID)
	binary.BigEndian.PutUint32(header[12:16], uint32(len(f.Payload)))

	if err := writeAll(w, header[:]); err != nil {
		return fmt.Errorf("write header: %w", err)
	}

	if err := writeAll(w, f.Payload); err != nil {
		return fmt.Errorf("write payload: %w", err)
	}

	return nil
}

func ReadFrame(r io.Reader) (Frame, error) {
	return readFrame(r, nil)
}

// Decoder reuses storage for received data frames.
// A data payload is valid only until the next Read call.
// Control frames retain independent payload ownership.
// A Decoder must be used by only one reader goroutine.
type Decoder struct {
	data []byte
}

func (d *Decoder) Read(r io.Reader) (Frame, error) {
	return readFrame(r, d)
}

func readFrame(r io.Reader, d *Decoder) (Frame, error) {
	var f Frame
	var header [HeaderSize]byte

	if _, err := io.ReadFull(r, header[:]); err != nil {
		return f, err
	}

	if string(header[0:4]) != Magic {
		return f, ErrInvalidMagic
	}

	if header[4] != Version {
		return f, ErrInvalidVersion
	}

	f.Type = FrameType(header[5])
	f.Flags = binary.BigEndian.Uint16(header[6:8])
	f.StreamID = binary.BigEndian.Uint32(header[8:12])

	length := binary.BigEndian.Uint32(header[12:16])

	if length > MaxPayloadSize {
		return Frame{}, ErrPayloadTooBig
	}

	if err := f.Validate(); err != nil {
		return Frame{}, err
	}

	if length > 0 {
		if d != nil && f.Type == TypeData && length <= 16*1024 {
			if cap(d.data) < int(length) {
				d.data = make([]byte, 16*1024)
			}
			f.Payload = d.data[:int(length):int(length)]
		} else {
			f.Payload = make([]byte, int(length))
		}

		if _, err := io.ReadFull(r, f.Payload); err != nil {
			return Frame{}, err
		}
	}

	return f, nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)

		if n < 0 || n > len(data) {
			return io.ErrShortWrite
		}

		if err != nil {
			return err
		}

		if n == 0 {
			return io.ErrShortWrite
		}

		data = data[n:]
	}

	return nil
}
