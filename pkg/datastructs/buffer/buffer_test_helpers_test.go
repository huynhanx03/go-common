package buffer

import (
	"bytes"
	"io"
	"testing"
)

func mustNewElastic(t testing.TB, maxStaticBytes int) *ElasticBuffer {
	t.Helper()
	buffer, err := NewElastic(maxStaticBytes)
	if err != nil {
		t.Fatalf("NewElastic(%d): %v", maxStaticBytes, err)
	}
	return buffer
}

func mustElasticWrite(t testing.TB, buffer *ElasticBuffer, data []byte) int {
	t.Helper()
	written, err := buffer.Write(data)
	if err != nil || written != len(data) {
		t.Fatalf("Write(%d bytes) = (%d, %v), want (%d, nil)", len(data), written, err, len(data))
	}
	return written
}

func mustElasticWritev(t testing.TB, buffer *ElasticBuffer, slices [][]byte) int {
	t.Helper()
	written, err := buffer.Writev(slices)
	var want int
	for _, slice := range slices {
		want += len(slice)
	}
	if err != nil || written != want {
		t.Fatalf("Writev() = (%d, %v), want (%d, nil)", written, err, want)
	}
	return written
}

func mustElasticRead(t testing.TB, buffer *ElasticBuffer, destination []byte) int {
	t.Helper()
	read, err := buffer.Read(destination)
	if err != nil {
		t.Fatalf("Read(%d bytes): %v", len(destination), err)
	}
	return read
}

func mustElasticPeek(t testing.TB, buffer *ElasticBuffer, size int) [][]byte {
	t.Helper()
	slices, err := buffer.Peek(size)
	if err != nil {
		t.Fatalf("Peek(%d): %v", size, err)
	}
	return slices
}

func mustElasticDiscard(t testing.TB, buffer *ElasticBuffer, size int) int {
	t.Helper()
	discarded, err := buffer.Discard(size)
	if err != nil {
		t.Fatalf("Discard(%d): %v", size, err)
	}
	return discarded
}

func mustElasticWriteTo(t testing.TB, buffer *ElasticBuffer, destination io.Writer) int64 {
	t.Helper()
	written, err := buffer.WriteTo(destination)
	if err != nil {
		t.Fatalf("WriteTo(): %v", err)
	}
	return written
}

func requireElasticContents(t testing.TB, buffer *ElasticBuffer, want []byte) {
	t.Helper()
	got := make([]byte, buffer.Buffered())
	read := mustElasticRead(t, buffer, got)
	if read != len(want) {
		t.Fatalf("buffer contents length = %d, want %d", read, len(want))
	}
	if !bytes.Equal(got, want) {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("buffer contents differ at byte %d: got % x, want % x", i, got[i], want[i])
			}
		}
		t.Fatal("buffer contents differ")
	}
}

func mustLinkedListRead(t testing.TB, buffer *LinkedListBuffer, destination []byte) int {
	t.Helper()
	read, err := buffer.Read(destination)
	if err != nil {
		t.Fatalf("Read(%d bytes): %v", len(destination), err)
	}
	return read
}

func mustElasticRingWrite(t testing.TB, ring *ElasticRing, data []byte) int {
	t.Helper()
	written, err := ring.Write(data)
	if err != nil || written != len(data) {
		t.Fatalf("Write(%d bytes) = (%d, %v), want (%d, nil)", len(data), written, err, len(data))
	}
	return written
}

func mustElasticRingRead(t testing.TB, ring *ElasticRing, destination []byte) int {
	t.Helper()
	read, err := ring.Read(destination)
	if err != nil {
		t.Fatalf("Read(%d bytes): %v", len(destination), err)
	}
	return read
}

func mustElasticRingDiscard(t testing.TB, ring *ElasticRing, size int) int {
	t.Helper()
	discarded, err := ring.Discard(size)
	if err != nil {
		t.Fatalf("Discard(%d): %v", size, err)
	}
	return discarded
}

func assertPanics(t *testing.T, action func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("expected operation to panic")
		}
	}()
	action()
}

func mustBufferWrite(t testing.TB, buffer *Buffer, data []byte) int {
	t.Helper()
	written, err := buffer.Write(data)
	if err != nil || written != len(data) {
		t.Fatalf("Write(%d bytes) = (%d, %v), want (%d, nil)", len(data), written, err, len(data))
	}
	return written
}

func writeTestSlices(buffer *Buffer, values [][]byte) {
	for _, value := range values {
		buffer.WriteSlice(value)
	}
}

func readAllSlices(t *testing.T, buffer *Buffer) [][]byte {
	t.Helper()

	var values [][]byte
	for offset := buffer.StartOffset(); offset >= 0 && offset < buffer.Len(); {
		value, next := buffer.Slice(offset)
		if value == nil {
			t.Fatalf("Slice(%d) returned nil before the end of the buffer", offset)
		}
		values = append(values, append([]byte(nil), value...))
		offset = next
	}
	return values
}

func requireSlicesEqual(t *testing.T, got, want [][]byte) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("slice count = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if !bytes.Equal(got[i], want[i]) {
			t.Fatalf("slice %d = %q, want %q", i, got[i], want[i])
		}
	}
}
