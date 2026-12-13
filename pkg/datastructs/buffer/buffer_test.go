package buffer

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

// Interface compliance checks (compile-time)
var _ io.Writer = (*Buffer)(nil)
var _ io.WriterTo = (*Buffer)(nil)
var _ io.ReaderFrom = (*Buffer)(nil)

// =============================================================================
// Method: New()
// =============================================================================

func TestNew(t *testing.T) {
	tests := []struct {
		name         string
		capacity     int
		wantMinSpace int
	}{
		{name: "requested capacity", capacity: 1024, wantMinSpace: 1024},
		{name: "zero uses default capacity", capacity: 0, wantMinSpace: defaultCapacity},
		{name: "small capacity uses default", capacity: 10, wantMinSpace: defaultCapacity},
		{name: "negative capacity uses default", capacity: -1, wantMinSpace: defaultCapacity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buffer := New(tt.capacity)
			if got := len(buffer.Data(0)); got < tt.wantMinSpace {
				t.Fatalf("available space = %d, want at least %d", got, tt.wantMinSpace)
			}
		})
	}
}

// =============================================================================
// Method: WithMaxLimit()
// =============================================================================

func TestWithMaxLimit(t *testing.T) {
	t.Run("allows writes up to the configured limit", func(t *testing.T) {
		buffer := New(100).WithMaxLimit(headerSize + 4)
		if _, err := buffer.Write([]byte("data")); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
		if got, want := string(buffer.Bytes()), "data"; got != want {
			t.Fatalf("Bytes() = %q, want %q", got, want)
		}
	})

	t.Run("zero leaves growth unbounded", func(t *testing.T) {
		buffer := New(100).WithMaxLimit(0)
		want := bytes.Repeat([]byte("x"), 2*defaultCapacity)
		if _, err := buffer.Write(want); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
		if !bytes.Equal(buffer.Bytes(), want) {
			t.Fatal("Bytes() did not preserve the complete write")
		}
	})
}

// =============================================================================
// Method: StartOffset()
// =============================================================================

func TestStartOffset(t *testing.T) {
	b := New(100)
	if b.StartOffset() != headerSize {
		t.Errorf("StartOffset = %d, want %d", b.StartOffset(), headerSize)
	}

	// After write
	mustBufferWrite(t, b, []byte("hello"))
	if b.StartOffset() != headerSize {
		t.Error("StartOffset should not change after write")
	}

	// After reset
	b.Reset()
	if b.StartOffset() != headerSize {
		t.Error("StartOffset should not change after reset")
	}
}

// =============================================================================
// Method: IsEmpty()
// =============================================================================

func TestIsEmpty(t *testing.T) {
	b := New(100)

	// New buffer
	if !b.IsEmpty() {
		t.Error("new buffer should be empty")
	}

	// After write
	mustBufferWrite(t, b, []byte("data"))
	if b.IsEmpty() {
		t.Error("buffer with data should not be empty")
	}

	// After reset
	b.Reset()
	if !b.IsEmpty() {
		t.Error("buffer after reset should be empty")
	}

	// After allocate
	b.Allocate(10)
	if b.IsEmpty() {
		t.Error("buffer after allocate should not be empty")
	}
}

// =============================================================================
// Method: Len() and LenNoPadding()
// =============================================================================

func TestLen(t *testing.T) {
	b := New(100)

	// New buffer
	if b.Len() != headerSize {
		t.Errorf("new buffer Len = %d, want %d", b.Len(), headerSize)
	}

	// After write
	mustBufferWrite(t, b, make([]byte, 10))
	if b.Len() != headerSize+10 {
		t.Errorf("after write Len = %d, want %d", b.Len(), headerSize+10)
	}

	// After reset
	b.Reset()
	if b.Len() != headerSize {
		t.Errorf("after reset Len = %d, want %d", b.Len(), headerSize)
	}
}

func TestLenNoPadding(t *testing.T) {
	b := New(100)

	// New buffer
	if b.LenNoPadding() != 0 {
		t.Errorf("new buffer LenNoPadding = %d, want 0", b.LenNoPadding())
	}

	// After write
	mustBufferWrite(t, b, make([]byte, 10))
	if b.LenNoPadding() != 10 {
		t.Errorf("after write LenNoPadding = %d, want 10", b.LenNoPadding())
	}

	mustBufferWrite(t, b, make([]byte, 90))
	if b.LenNoPadding() != 100 {
		t.Errorf("after more writes LenNoPadding = %d, want 100", b.LenNoPadding())
	}

	// After reset
	b.Reset()
	if b.LenNoPadding() != 0 {
		t.Errorf("after reset LenNoPadding = %d, want 0", b.LenNoPadding())
	}
}

// =============================================================================
// Method: Bytes()
// =============================================================================

func TestBytes(t *testing.T) {
	b := New(100)

	// Empty
	if len(b.Bytes()) != 0 {
		t.Error("empty buffer Bytes should be empty")
	}

	// After write
	mustBufferWrite(t, b, []byte("hello"))
	if !bytes.Equal(b.Bytes(), []byte("hello")) {
		t.Errorf("Bytes = %q, want %q", b.Bytes(), "hello")
	}

	// After reset
	b.Reset()
	if len(b.Bytes()) != 0 {
		t.Error("after reset Bytes should be empty")
	}

	// Multiple writes
	mustBufferWrite(t, b, []byte("A"))
	mustBufferWrite(t, b, []byte("B"))
	if !bytes.Equal(b.Bytes(), []byte("AB")) {
		t.Errorf("Bytes = %q, want %q", b.Bytes(), "AB")
	}
}

func TestBytes_LargeData(t *testing.T) {
	b := New(100)
	data := make([]byte, 10*1024) // 10KB
	for i := range data {
		data[i] = byte(i % 256)
	}
	mustBufferWrite(t, b, data)
	if !bytes.Equal(b.Bytes(), data) {
		t.Error("large data mismatch")
	}
}

// =============================================================================
// Method: Grow()
// =============================================================================

func TestGrow(t *testing.T) {
	buffer := New(100)
	if _, err := buffer.Write([]byte("hello")); err != nil {
		t.Fatalf("initial Write() error = %v", err)
	}

	want := bytes.Repeat([]byte("x"), 2*defaultCapacity)
	if _, err := buffer.Write(want); err != nil {
		t.Fatalf("Write() after growth error = %v", err)
	}

	got := buffer.Bytes()
	if wantLength := len("hello") + len(want); len(got) != wantLength {
		t.Fatalf("Bytes() length = %d, want %d", len(got), wantLength)
	}
	if gotPrefix, wantPrefix := got[:len("hello")], []byte("hello"); !bytes.Equal(gotPrefix, wantPrefix) {
		t.Fatalf("Bytes() prefix after growth = %q, want %q", gotPrefix, wantPrefix)
	}
	if gotSuffix := got[len("hello"):]; !bytes.Equal(gotSuffix, want) {
		t.Fatal("Bytes() did not preserve the write that triggered growth")
	}
}

func TestGrow_PanicNilData(t *testing.T) {
	b := New(100)
	b.Release()
	assertPanics(t, func() { b.Grow(10) })
}

func TestGrow_PanicMaxLimit(t *testing.T) {
	b := New(100).WithMaxLimit(headerSize + 4)
	assertPanics(t, func() { _, _ = b.Write([]byte("hello")) })
}

// =============================================================================
// Method: Allocate()
// =============================================================================

func TestAllocate(t *testing.T) {
	b := New(200)

	// Happy path
	slice := b.Allocate(20)
	if len(slice) != 20 {
		t.Errorf("Allocate len = %d, want 20", len(slice))
	}

	// Triggers grow
	b = New(100)
	slice = b.Allocate(200)
	if len(slice) != 200 {
		t.Errorf("Allocate after grow len = %d, want 200", len(slice))
	}

	// Zero
	b = New(100)
	slice = b.Allocate(0)
	if len(slice) != 0 {
		t.Error("Allocate(0) should return empty slice")
	}

	// Multiple
	b = New(200)
	b.Allocate(10)
	b.Allocate(10)
	b.Allocate(10)
	if b.LenNoPadding() != 30 {
		t.Errorf("after 3 allocates LenNoPadding = %d, want 30", b.LenNoPadding())
	}
}

func TestAllocate_Writable(t *testing.T) {
	b := New(100)
	slice := b.Allocate(5)
	copy(slice, []byte("hello"))
	if !bytes.Equal(b.Bytes(), []byte("hello")) {
		t.Error("data written to allocated slice should be in buffer")
	}
}

// =============================================================================
// Method: AllocateOffset()
// =============================================================================

func TestAllocateOffset(t *testing.T) {
	b := New(200)

	// First call
	offset := b.AllocateOffset(20)
	if offset != headerSize {
		t.Errorf("first AllocateOffset = %d, want %d", offset, headerSize)
	}

	// Second call
	offset = b.AllocateOffset(20)
	if offset != headerSize+20 {
		t.Errorf("second AllocateOffset = %d, want %d", offset, headerSize+20)
	}

	// Zero
	b = New(100)
	startOffset := b.Len()
	offset = b.AllocateOffset(0)
	if offset != startOffset {
		t.Errorf("AllocateOffset(0) = %d, want %d", offset, startOffset)
	}
}

// =============================================================================
// Method: Write()
// =============================================================================

func TestWrite(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
	}{
		{name: "non-empty input", input: []byte("hello")},
		{name: "empty input", input: []byte{}},
		{name: "nil input", input: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := New(100)
			n, err := b.Write(tt.input)
			if err != nil {
				t.Fatalf("Write() error = %v", err)
			}
			if n != len(tt.input) {
				t.Fatalf("Write() count = %d, want %d", n, len(tt.input))
			}
			if !bytes.Equal(b.Bytes(), tt.input) {
				t.Fatalf("Bytes() = %q, want %q", b.Bytes(), tt.input)
			}
		})
	}
}

func TestWrite_Large(t *testing.T) {
	b := New(100)
	data := make([]byte, 1<<20) // 1MB
	for i := range data {
		data[i] = byte(i % 251)
	}
	n, err := b.Write(data)
	if err != nil {
		t.Fatalf("Write error: %v", err)
	}
	if n != len(data) {
		t.Errorf("n = %d, want %d", n, len(data))
	}
	if !bytes.Equal(b.Bytes(), data) {
		t.Fatal("Bytes() does not match the large write")
	}
}

func TestWrite_Multiple(t *testing.T) {
	b := New(100)
	for i := 0; i < 5; i++ {
		mustBufferWrite(t, b, []byte("X"))
	}
	if !bytes.Equal(b.Bytes(), []byte("XXXXX")) {
		t.Errorf("Bytes = %q, want %q", b.Bytes(), "XXXXX")
	}
}

func TestWrite_AfterReset(t *testing.T) {
	b := New(100)
	mustBufferWrite(t, b, []byte("old"))
	b.Reset()
	mustBufferWrite(t, b, []byte("new"))
	if !bytes.Equal(b.Bytes(), []byte("new")) {
		t.Errorf("Bytes = %q, want %q", b.Bytes(), "new")
	}
}

// =============================================================================
// Method: Reset()
// =============================================================================

func TestReset(t *testing.T) {
	b := New(100)
	mustBufferWrite(t, b, []byte("data"))
	b.Reset()

	if !b.IsEmpty() {
		t.Error("after Reset buffer should be empty")
	}
	if b.Len() != headerSize {
		t.Errorf("after Reset Len = %d, want %d", b.Len(), headerSize)
	}
}

func TestReset_PreservesCap(t *testing.T) {
	b := New(100)
	mustBufferWrite(t, b, make([]byte, 500)) // trigger grow
	spaceBefore := len(b.Data(0))
	b.Reset()
	if got := len(b.Data(0)); got != spaceBefore {
		t.Errorf("available space after Reset() = %d, want %d", got, spaceBefore)
	}
}

func TestReset_Reusable(t *testing.T) {
	b := New(100)
	mustBufferWrite(t, b, []byte("first"))
	b.Reset()
	mustBufferWrite(t, b, []byte("second"))
	if !bytes.Equal(b.Bytes(), []byte("second")) {
		t.Error("buffer should be reusable after Reset")
	}
}

func TestReset_Multiple(t *testing.T) {
	b := New(100)
	for i := 0; i < 3; i++ {
		mustBufferWrite(t, b, []byte("data"))
		b.Reset()
		if !b.IsEmpty() {
			t.Errorf("reset %d: buffer should be empty", i)
		}
	}
}

// =============================================================================
// Method: Release()
// =============================================================================

func TestRelease(t *testing.T) {
	released := 0
	buffer := New(100)
	buffer.ReleaseFn = func() { released++ }

	if err := buffer.Release(); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if released != 1 {
		t.Fatalf("release callback count = %d, want 1", released)
	}
}

// =============================================================================
// Method: WriteTo()
// =============================================================================

func TestWriteTo(t *testing.T) {
	b := New(100)
	mustBufferWrite(t, b, []byte("hello"))

	var dst bytes.Buffer
	n, err := b.WriteTo(&dst)
	if err != nil {
		t.Fatalf("WriteTo error: %v", err)
	}
	if n != 5 {
		t.Errorf("n = %d, want 5", n)
	}
	if !bytes.Equal(dst.Bytes(), []byte("hello")) {
		t.Errorf("dst = %q, want %q", dst.Bytes(), "hello")
	}
}

func TestWriteTo_Empty(t *testing.T) {
	b := New(100)
	var dst bytes.Buffer
	n, err := b.WriteTo(&dst)
	if err != nil {
		t.Fatalf("WriteTo error: %v", err)
	}
	if n != 0 {
		t.Errorf("n = %d, want 0", n)
	}
}

func TestWriteTo_Large(t *testing.T) {
	b := New(100)
	data := make([]byte, 10*1024)
	for i := range data {
		data[i] = byte(i % 251)
	}
	mustBufferWrite(t, b, data)

	var dst bytes.Buffer
	n, err := b.WriteTo(&dst)
	if err != nil {
		t.Fatalf("WriteTo error: %v", err)
	}
	if n != int64(len(data)) {
		t.Errorf("n = %d, want %d", n, len(data))
	}
	if !bytes.Equal(dst.Bytes(), data) {
		t.Fatal("WriteTo() did not write all buffer bytes")
	}
}

type errorWriter struct{}

var errBufferTestWrite = errors.New("write error")

func (w errorWriter) Write(p []byte) (int, error) {
	return 0, errBufferTestWrite
}

func TestWriteTo_Error(t *testing.T) {
	b := New(100)
	mustBufferWrite(t, b, []byte("data"))
	if n, err := b.WriteTo(errorWriter{}); n != 0 || !errors.Is(err, errBufferTestWrite) {
		t.Fatalf("WriteTo error result = (%d, %v), want (0, write error)", n, err)
	}
}

type partialErrorWriter struct {
	count int
	err   error
}

func (w partialErrorWriter) Write(p []byte) (int, error) { return w.count, w.err }

func TestWriteToPreservesPartialCountAndError(t *testing.T) {
	b := New(100)
	mustBufferWrite(t, b, []byte("payload"))
	writeErr := errors.New("partial write")

	n, err := b.WriteTo(partialErrorWriter{count: 3, err: writeErr})
	if n != 3 || !errors.Is(err, writeErr) {
		t.Fatalf("WriteTo = (%d, %v), want (3, partial write)", n, err)
	}
}

// =============================================================================
// Method: ReadFrom()
// =============================================================================

func TestReadFrom(t *testing.T) {
	b := New(100)
	r := strings.NewReader("hello")
	n, err := b.ReadFrom(r)
	if err != nil {
		t.Fatalf("ReadFrom error: %v", err)
	}
	if n != 5 {
		t.Errorf("n = %d, want 5", n)
	}
	if !bytes.Equal(b.Bytes(), []byte("hello")) {
		t.Errorf("Bytes = %q, want %q", b.Bytes(), "hello")
	}
}

func TestReadFrom_Large(t *testing.T) {
	b := New(100)
	data := make([]byte, 100*1024) // 100KB
	for i := range data {
		data[i] = byte(i % 251)
	}
	r := bytes.NewReader(data)
	n, err := b.ReadFrom(r)
	if err != nil {
		t.Fatalf("ReadFrom error: %v", err)
	}
	if n != int64(len(data)) {
		t.Errorf("n = %d, want %d", n, len(data))
	}
	if !bytes.Equal(b.Bytes(), data) {
		t.Fatal("Bytes() does not match the data read")
	}
}

func TestReadFrom_Empty(t *testing.T) {
	b := New(100)
	r := strings.NewReader("")
	n, err := b.ReadFrom(r)
	if err != nil {
		t.Fatalf("ReadFrom error: %v", err)
	}
	if n != 0 {
		t.Errorf("n = %d, want 0", n)
	}
}

type errorReader struct{}

var errBufferTestRead = errors.New("read error")

func (r errorReader) Read(p []byte) (int, error) {
	return 0, errBufferTestRead
}

func TestReadFrom_Error(t *testing.T) {
	b := New(100)
	if n, err := b.ReadFrom(errorReader{}); n != 0 || !errors.Is(err, errBufferTestRead) {
		t.Fatalf("ReadFrom error result = (%d, %v), want (0, read error)", n, err)
	}
}

type partialErrorReader struct {
	data []byte
	err  error
}

func (r partialErrorReader) Read(p []byte) (int, error) {
	n := copy(p, r.data)
	return n, r.err
}

func TestReadFromKeepsBytesReturnedWithError(t *testing.T) {
	b := New(100)
	readErr := errors.New("partial read")
	data := []byte("payload")

	n, err := b.ReadFrom(partialErrorReader{data: data, err: readErr})
	if n != int64(len(data)) || !errors.Is(err, readErr) {
		t.Fatalf("ReadFrom = (%d, %v), want (%d, partial read)", n, err, len(data))
	}
	if !bytes.Equal(b.Bytes(), data) {
		t.Fatalf("buffer after partial read = %q, want %q", b.Bytes(), data)
	}
}

// =============================================================================
// Method: Data()
// =============================================================================

func TestData(t *testing.T) {
	b := New(100)

	available := b.Data(0)
	if len(available) == 0 {
		t.Fatal("Data(0) returned no writable space")
	}

	if got, want := len(b.Data(50)), len(available)-50; got != want {
		t.Errorf("Data(50) length = %d, want %d", got, want)
	}

	if got := len(b.Data(len(available))); got != 0 {
		t.Errorf("Data(end) length = %d, want 0", got)
	}
}

func TestData_PanicOutOfBounds(t *testing.T) {
	b := New(100)
	assertPanics(t, func() { b.Data(len(b.Data(0)) + 1) })
}

func TestData_AfterGrow(t *testing.T) {
	b := New(100)
	spaceBefore := len(b.Data(0))
	b.Grow(2 * defaultCapacity)
	if got := len(b.Data(0)); got <= spaceBefore {
		t.Errorf("available space after Grow() = %d, want more than %d", got, spaceBefore)
	}
}
