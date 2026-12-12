package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	for typ := TypeHello; typ <= TypeGoAway; typ++ {
		f := Frame{
			Type:    typ,
			Payload: []byte("netbridge-test"),
		}

		switch typ {
		case TypeOpen, TypeData, TypeClose, TypeWindowUpdate:
			f.StreamID = 1
		}

		var buf bytes.Buffer

		if err := WriteFrame(&buf, f); err != nil {
			t.Fatal(err)
		}

		got, err := ReadFrame(&buf)
		if err != nil {
			t.Fatal(err)
		}

		if got.Type != f.Type ||
			got.StreamID != f.StreamID ||
			got.Flags != f.Flags ||
			!bytes.Equal(got.Payload, f.Payload) {
			t.Fatal("frame mismatch")
		}
	}
}

func TestHeaderFormat(t *testing.T) {
	var buf bytes.Buffer

	f := Frame{
		Type:     TypeData,
		StreamID: 42,
		Payload:  []byte("abc"),
	}

	if err := WriteFrame(&buf, f); err != nil {
		t.Fatal(err)
	}

	raw := buf.Bytes()

	if len(raw) != HeaderSize+3 {
		t.Fatal("incorrect frame length")
	}

	if string(raw[:4]) != Magic {
		t.Fatal("incorrect magic")
	}

	if raw[4] != Version {
		t.Fatal("incorrect version")
	}

	if raw[5] != byte(TypeData) {
		t.Fatal("incorrect frame type")
	}

	if binary.BigEndian.Uint32(raw[8:12]) != 42 {
		t.Fatal("incorrect stream ID")
	}

	if binary.BigEndian.Uint32(raw[12:16]) != 3 {
		t.Fatal("incorrect payload length")
	}
}

func TestPayloadLimit(t *testing.T) {
	var buf bytes.Buffer

	f := Frame{
		Type:     TypeData,
		StreamID: 1,
		Payload:  make([]byte, MaxPayloadSize),
	}

	if err := WriteFrame(&buf, f); err != nil {
		t.Fatal(err)
	}

	got, err := ReadFrame(&buf)
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Payload) != MaxPayloadSize {
		t.Fatal("incorrect payload size")
	}

	f.Payload = make([]byte, MaxPayloadSize+1)

	if !errors.Is(WriteFrame(&buf, f), ErrPayloadTooBig) {
		t.Fatal("oversized payload accepted")
	}
}

func TestMalformedFrames(t *testing.T) {
	var buf bytes.Buffer

	err := WriteFrame(&buf, Frame{
		Type:     TypeData,
		StreamID: 1,
		Payload:  []byte("test"),
	})

	if err != nil {
		t.Fatal(err)
	}

	original := buf.Bytes()

	cases := []struct {
		name   string
		modify func([]byte)
		want   error
	}{
		{"magic", func(b []byte) {
			b[0] = 0
		}, ErrInvalidMagic},

		{"version", func(b []byte) {
			b[4] = 255
		}, ErrInvalidVersion},

		{"type", func(b []byte) {
			b[5] = 255
		}, ErrInvalidType},

		{"flags", func(b []byte) {
			b[7] = 1
		}, ErrInvalidFlags},

		{"stream", func(b []byte) {
			binary.BigEndian.PutUint32(b[8:12], 0)
		}, ErrInvalidStream},

		{"length", func(b []byte) {
			binary.BigEndian.PutUint32(b[12:16], MaxPayloadSize+1)
		}, ErrPayloadTooBig},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := append([]byte(nil), original...)
			tc.modify(raw)

			_, err := ReadFrame(bytes.NewReader(raw))

			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestTruncatedFrames(t *testing.T) {
	var buf bytes.Buffer

	if err := WriteFrame(&buf, Frame{
		Type:     TypeData,
		StreamID: 1,
		Payload:  []byte("hello"),
	}); err != nil {
		t.Fatal(err)
	}

	raw := buf.Bytes()

	for n := 0; n < len(raw); n++ {
		_, err := ReadFrame(bytes.NewReader(raw[:n]))

		if err == nil {
			t.Fatalf("truncated frame accepted at %d", n)
		}
	}
}

func TestInvalidStream(t *testing.T) {
	cases := []Frame{
		{Type: TypeData},
		{Type: TypeOpen},
		{Type: TypeClose},
		{Type: TypeWindowUpdate},
		{Type: TypePing, StreamID: 1},
		{Type: TypeAuth, StreamID: 1},
	}

	for _, f := range cases {
		if !errors.Is(f.Validate(), ErrInvalidStream) {
			t.Fatal("invalid stream accepted")
		}
	}
}

type shortWriter struct {
	buf bytes.Buffer
}

func (w *shortWriter) Write(p []byte) (int, error) {
	if len(p) > 3 {
		p = p[:3]
	}

	return w.buf.Write(p)
}

func TestShortWrites(t *testing.T) {
	w := &shortWriter{}

	f := Frame{
		Type:     TypeData,
		StreamID: 1,
		Payload:  []byte("short-write-test"),
	}

	if err := WriteFrame(w, f); err != nil {
		t.Fatal(err)
	}

	got, err := ReadFrame(&w.buf)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got.Payload, f.Payload) {
		t.Fatal("payload mismatch")
	}
}

type zeroWriter struct{}

func (zeroWriter) Write([]byte) (int, error) {
	return 0, nil
}

func TestZeroWriter(t *testing.T) {
	err := WriteFrame(zeroWriter{}, Frame{Type: TypePing})

	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatal("expected short write error")
	}
}

func TestMultipleFrames(t *testing.T) {
	var buf bytes.Buffer

	for i := 0; i < 100; i++ {
		err := WriteFrame(&buf, Frame{
			Type:     TypeData,
			StreamID: uint32(i + 1),
			Payload:  []byte("test"),
		})

		if err != nil {
			t.Fatal(err)
		}
	}

	for i := 0; i < 100; i++ {
		f, err := ReadFrame(&buf)
		if err != nil {
			t.Fatal(err)
		}

		if f.StreamID != uint32(i+1) {
			t.Fatal("stream order mismatch")
		}
	}

	if buf.Len() != 0 {
		t.Fatal("unexpected remaining data")
	}
}

func FuzzReadFrame(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("NBP1"))
	f.Add(make([]byte, HeaderSize))

	var seed bytes.Buffer

	if err := WriteFrame(&seed, Frame{
		Type:     TypeData,
		StreamID: 1,
		Payload:  []byte("fuzz-seed"),
	}); err != nil {
		f.Fatal(err)
	}

	f.Add(seed.Bytes())

	f.Fuzz(func(t *testing.T, data []byte) {
		frame, err := ReadFrame(bytes.NewReader(data))

		if err != nil {
			return
		}

		if err := frame.Validate(); err != nil {
			t.Fatal(err)
		}

		var buf bytes.Buffer

		if err := WriteFrame(&buf, frame); err != nil {
			t.Fatal(err)
		}

		decoded, err := ReadFrame(&buf)
		if err != nil {
			t.Fatal(err)
		}

		if decoded.Type != frame.Type ||
			decoded.Flags != frame.Flags ||
			decoded.StreamID != frame.StreamID ||
			!bytes.Equal(decoded.Payload, frame.Payload) {
			t.Fatal("round-trip mismatch")
		}
	})
}
