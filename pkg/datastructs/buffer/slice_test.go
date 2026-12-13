package buffer

import (
	"bytes"
	"testing"
)

func TestNewSliceExposesInputBytes(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
	}{
		{name: "data", input: []byte("hello")},
		{name: "empty slice", input: []byte{}},
		{name: "nil slice", input: nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			buffer := NewSlice(test.input)
			if got := buffer.Len(); got != len(test.input) {
				t.Fatalf("Len() = %d, want %d", got, len(test.input))
			}
			if got := buffer.Bytes(); !bytes.Equal(got, test.input) {
				t.Fatalf("Bytes() = %q, want %q", got, test.input)
			}
		})
	}
}

func TestNewSliceExposesLargeInput(t *testing.T) {
	want := make([]byte, 10*1024)
	for i := range want {
		want[i] = byte(i % 251)
	}

	buffer := NewSlice(want)
	if got := buffer.Len(); got != len(want) {
		t.Fatalf("Len() = %d, want %d", got, len(want))
	}
	if !bytes.Equal(buffer.Bytes(), want) {
		t.Fatal("Bytes() does not match the large input")
	}
}

func TestNewSliceRetainsCallerOwnedStorage(t *testing.T) {
	input := []byte("hello")
	buffer := NewSlice(input)

	input[0] = 'H'

	if got, want := string(buffer.Bytes()), "Hello"; got != want {
		t.Fatalf("Bytes() after caller mutation = %q, want %q", got, want)
	}
}

func TestNewSliceReadsExistingLengthPrefixedData(t *testing.T) {
	// Eight-byte big-endian length followed by the payload.
	buffer := NewSlice([]byte{0, 0, 0, 0, 0, 0, 0, 5, 'h', 'e', 'l', 'l', 'o'})

	got, next := buffer.Slice(0)
	if string(got) != "hello" {
		t.Fatalf("Slice(0) = %q, want %q", got, "hello")
	}
	if next != -1 {
		t.Fatalf("next offset = %d, want -1", next)
	}
}

func TestSliceAllocateReturnsWritablePayload(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{name: "payload", data: []byte("hello")},
		{name: "empty payload", data: []byte{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			buffer := New(200)
			allocated := buffer.SliceAllocate(len(test.data))
			if len(allocated) != len(test.data) {
				t.Fatalf("allocated length = %d, want %d", len(allocated), len(test.data))
			}
			copy(allocated, test.data)

			got, next := buffer.Slice(buffer.StartOffset())
			if got == nil {
				t.Fatal("Slice() returned nil for a stored record")
			}
			if !bytes.Equal(got, test.data) {
				t.Fatalf("Slice() = %q, want %q", got, test.data)
			}
			if next != -1 {
				t.Fatalf("next offset = %d, want -1", next)
			}
		})
	}
}

func TestSliceAllocateSupportsLargePayloads(t *testing.T) {
	want := make([]byte, 10*1024)
	for i := range want {
		want[i] = byte(i % 251)
	}

	buffer := New(100)
	allocated := buffer.SliceAllocate(len(want))
	copy(allocated, want)

	got, next := buffer.Slice(buffer.StartOffset())
	if !bytes.Equal(got, want) {
		t.Fatal("Slice() did not return the full allocated payload")
	}
	if next != -1 {
		t.Fatalf("next offset = %d, want -1", next)
	}
}

func TestSliceAllocateKeepsAllocatedPayloadsInOrder(t *testing.T) {
	buffer := New(200)
	for _, value := range [][]byte{[]byte("first"), []byte("second"), []byte("third")} {
		copy(buffer.SliceAllocate(len(value)), value)
	}

	want := [][]byte{[]byte("first"), []byte("second"), []byte("third")}
	requireSlicesEqual(t, readAllSlices(t, buffer), want)
}

func TestWriteSliceRoundTripsInputs(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
	}{
		{name: "data", input: []byte("hello")},
		{name: "empty payload", input: []byte{}},
		{name: "nil payload", input: nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			buffer := New(200)
			buffer.WriteSlice(test.input)

			got, next := buffer.Slice(buffer.StartOffset())
			if got == nil {
				t.Fatal("Slice() returned nil for a stored record")
			}
			if !bytes.Equal(got, test.input) {
				t.Fatalf("Slice() = %q, want %q", got, test.input)
			}
			if next != -1 {
				t.Fatalf("next offset = %d, want -1", next)
			}
		})
	}
}

func TestWriteSliceSupportsLargePayloads(t *testing.T) {
	want := make([]byte, 10*1024)
	for i := range want {
		want[i] = byte(i % 251)
	}

	buffer := New(100)
	buffer.WriteSlice(want)

	got, next := buffer.Slice(buffer.StartOffset())
	if !bytes.Equal(got, want) {
		t.Fatal("Slice() did not return the complete payload")
	}
	if next != -1 {
		t.Fatalf("next offset = %d, want -1", next)
	}
}

func TestWriteSliceRoundTripsMultiplePayloads(t *testing.T) {
	buffer := New(500)
	want := [][]byte{
		[]byte("short"),
		{},
		bytes.Repeat([]byte{1}, 100),
		[]byte("medium length payload"),
		bytes.Repeat([]byte{2}, 500),
	}
	writeTestSlices(buffer, want)

	requireSlicesEqual(t, readAllSlices(t, buffer), want)
}

func TestSliceReturnsNoPayloadOutsideWrittenData(t *testing.T) {
	buffer := New(200)
	buffer.WriteSlice([]byte("data"))

	for _, offset := range []int{buffer.Len(), buffer.Len() + 100} {
		got, next := buffer.Slice(offset)
		if got != nil {
			t.Errorf("Slice(%d) payload = %q, want nil", offset, got)
		}
		if next != -1 {
			t.Errorf("Slice(%d) next offset = %d, want -1", offset, next)
		}
	}
}

func TestSliceReturnsNoPayloadAfterReset(t *testing.T) {
	buffer := New(200)
	buffer.WriteSlice([]byte("data"))
	buffer.Reset()

	got, next := buffer.Slice(buffer.StartOffset())
	if got != nil {
		t.Fatalf("Slice() after Reset() payload = %q, want nil", got)
	}
	if next != -1 {
		t.Fatalf("Slice() after Reset() next offset = %d, want -1", next)
	}
}

func TestSlicePreservesAnEmptyPayloadAsARecord(t *testing.T) {
	buffer := New(200)
	buffer.WriteSlice([]byte{})

	got, next := buffer.Slice(buffer.StartOffset())
	if got == nil {
		t.Fatal("Slice() returned nil for a stored empty payload")
	}
	if len(got) != 0 {
		t.Fatalf("payload length = %d, want 0", len(got))
	}
	if next != -1 {
		t.Fatalf("next offset = %d, want -1", next)
	}
}
