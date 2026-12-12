package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestDecoderDataReuse(t *testing.T) {
	var wire bytes.Buffer
	var d Decoder

	for i := 1; i <= 100; i++ {
		payload := bytes.Repeat([]byte{byte(i)}, 16384)
		if err := WriteFrame(&wire, Frame{
			Type: TypeData, StreamID: uint32(i),
			Payload: payload,
		}); err != nil {
			t.Fatal(err)
		}
	}

	var first *byte
	for i := 1; i <= 100; i++ {
		f, err := d.Read(&wire)
		if err != nil {
			t.Fatal(err)
		}
		if f.StreamID != uint32(i) ||
			!bytes.Equal(f.Payload,
				bytes.Repeat([]byte{byte(i)}, 16384)) {
			t.Fatal("data mismatch")
		}
		if i == 1 {
			first = &f.Payload[0]
		} else if first != &f.Payload[0] {
			t.Fatal("data storage not reused")
		}
	}

	t.Log("100 data frames reused one receive buffer")
}

func TestDecoderControlOwnership(t *testing.T) {
	var wire bytes.Buffer
	var d Decoder

	frames := []Frame{
		{Type: TypePing, Payload: []byte("ping-token")},
		{Type: TypeData, StreamID: 1, Payload: []byte("first")},
		{Type: TypeData, StreamID: 2, Payload: []byte("other")},
		{Type: TypePong, Payload: []byte("pong-token")},
	}

	for _, f := range frames {
		if err := WriteFrame(&wire, f); err != nil {
			t.Fatal(err)
		}
	}

	ping, err := d.Read(&wire)
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 3; i++ {
		if _, err := d.Read(&wire); err != nil {
			t.Fatal(err)
		}
	}

	if string(ping.Payload) != "ping-token" {
		t.Fatal("control payload overwritten")
	}

	t.Log("Control frame ownership preserved")
}

func TestDecoderIndependentReaders(t *testing.T) {
	var a, b Decoder
	var left, right bytes.Buffer

	for _, item := range []struct {
		w       *bytes.Buffer
		payload string
	}{
		{&left, "reader-one"},
		{&right, "reader-two"},
	} {
		if err := WriteFrame(item.w, Frame{
			Type: TypeData, StreamID: 1,
			Payload: []byte(item.payload),
		}); err != nil {
			t.Fatal(err)
		}
	}

	f, err := a.Read(&left)
	if err != nil {
		t.Fatal(err)
	}
	g, err := b.Read(&right)
	if err != nil {
		t.Fatal(err)
	}

	if string(f.Payload) != "reader-one" ||
		string(g.Payload) != "reader-two" ||
		&f.Payload[0] == &g.Payload[0] {
		t.Fatal("reader isolation failure")
	}
}

func TestDecoderOriginalReadOwnership(t *testing.T) {
	var wire bytes.Buffer

	for _, payload := range []string{"first", "other"} {
		if err := WriteFrame(&wire, Frame{
			Type: TypeData, StreamID: 1,
			Payload: []byte(payload),
		}); err != nil {
			t.Fatal(err)
		}
	}

	first, err := ReadFrame(&wire)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFrame(&wire); err != nil {
		t.Fatal(err)
	}
	if string(first.Payload) != "first" {
		t.Fatal("original ownership changed")
	}
}

func TestDecoderLimits(t *testing.T) {
	var wire bytes.Buffer
	var d Decoder

	payload := bytes.Repeat([]byte{0xAB}, MaxPayloadSize)

	if err := WriteFrame(&wire, Frame{
		Type: TypeData, StreamID: 1, Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}

	raw := append([]byte(nil), wire.Bytes()...)
	f, err := d.Read(&wire)
	if err != nil || !bytes.Equal(f.Payload, payload) {
		t.Fatal("valid protocol limit rejected")
	}

	binary.BigEndian.PutUint32(raw[12:16], MaxPayloadSize+1)

	if _, err := d.Read(bytes.NewReader(raw)); !errors.Is(err, ErrPayloadTooBig) {
		t.Fatalf("unexpected oversized result: %v", err)
	}

	if cap(d.data) > 16384 {
		t.Fatal("oversized reusable storage")
	}
}

func TestDecoderTruncatedData(t *testing.T) {
	var wire bytes.Buffer
	var d Decoder

	if err := WriteFrame(&wire, Frame{
		Type: TypeData, StreamID: 1,
		Payload: []byte("payload"),
	}); err != nil {
		t.Fatal(err)
	}

	raw := wire.Bytes()

	for n := 0; n < len(raw); n++ {
		if _, err := d.Read(bytes.NewReader(raw[:n])); err == nil {
			t.Fatalf("accepted truncated frame at %d", n)
		}
	}
}

func BenchmarkFrameDecoder(b *testing.B) {
	var wire bytes.Buffer
	if err := WriteFrame(&wire, Frame{
		Type: TypeData, StreamID: 1,
		Payload: make([]byte, 16384),
	}); err != nil {
		b.Fatal(err)
	}

	raw := wire.Bytes()

	b.Run("Original", func(b *testing.B) {
		var r bytes.Reader
		b.ReportAllocs()
		b.SetBytes(16384)
		for i := 0; i < b.N; i++ {
			r.Reset(raw)
			if _, err := ReadFrame(&r); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Reusable", func(b *testing.B) {
		var r bytes.Reader
		var d Decoder
		b.ReportAllocs()
		b.SetBytes(16384)
		for i := 0; i < b.N; i++ {
			r.Reset(raw)
			if _, err := d.Read(&r); err != nil {
				b.Fatal(err)
			}
		}
	})
}
