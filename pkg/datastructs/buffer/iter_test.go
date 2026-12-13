package buffer

import (
	"bytes"
	"errors"
	"testing"
)

func TestSliceIterate(t *testing.T) {
	tests := []struct {
		name          string
		input         [][]byte
		afterReset    bool
		failAtCall    int
		wantCalls     int
		wantCollected [][]byte
		wantErr       bool
	}{
		{name: "empty buffer"},
		{name: "one slice", input: [][]byte{[]byte("hello")}, wantCalls: 1, wantCollected: [][]byte{[]byte("hello")}},
		{
			name:          "multiple slices preserve order",
			input:         [][]byte{[]byte("first"), []byte("second"), []byte("third")},
			wantCalls:     3,
			wantCollected: [][]byte{[]byte("first"), []byte("second"), []byte("third")},
		},
		{name: "reset buffer has no slices", input: [][]byte{[]byte("old")}, afterReset: true},
		{
			name:       "callback error stops the first slice",
			input:      [][]byte{[]byte("first"), []byte("second")},
			failAtCall: 1,
			wantCalls:  1,
			wantErr:    true,
		},
		{
			name:          "callback error stops after the prior slice",
			input:         [][]byte{[]byte("first"), []byte("second"), []byte("third")},
			failAtCall:    2,
			wantCalls:     2,
			wantCollected: [][]byte{[]byte("first")},
			wantErr:       true,
		},
	}

	wantErr := errors.New("callback failed")

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			b := New(200)
			writeTestSlices(b, test.input)
			if test.afterReset {
				b.Reset()
			}

			var collected [][]byte
			calls := 0

			err := b.SliceIterate(func(p []byte) error {
				calls++
				if calls == test.failAtCall {
					return wantErr
				}
				collected = append(collected, append([]byte(nil), p...))
				return nil
			})

			if test.wantErr {
				if !errors.Is(err, wantErr) {
					t.Fatalf("SliceIterate() error = %v, want callback error", err)
				}
			} else if err != nil {
				t.Fatalf("SliceIterate() error = %v, want nil", err)
			}
			if calls != test.wantCalls {
				t.Errorf("callback calls = %d, want %d", calls, test.wantCalls)
			}
			requireSlicesEqual(t, collected, test.wantCollected)
		})
	}
}

func TestSliceIterate_LargeData(t *testing.T) {
	b := New(100)
	data := make([]byte, 10*1024) // 10KB
	for i := range data {
		data[i] = byte(i % 256)
	}
	b.WriteSlice(data)

	var collected []byte
	err := b.SliceIterate(func(p []byte) error {
		collected = append(collected, p...)
		return nil
	})

	if err != nil {
		t.Fatalf("SliceIterate error: %v", err)
	}
	if !bytes.Equal(collected, data) {
		t.Error("large data mismatch")
	}
}

func TestSliceOffsets(t *testing.T) {
	tests := []struct {
		name        string
		setup       func() *Buffer
		wantOffsets []int
	}{
		{
			name:  "empty buffer has no slice offsets",
			setup: func() *Buffer { return New(100) },
		},
		{
			name: "one slice",
			setup: func() *Buffer {
				b := New(100)
				b.WriteSlice([]byte("test"))
				return b
			},
			wantOffsets: []int{headerSize},
		},
		{
			name: "multiple slices",
			setup: func() *Buffer {
				b := New(200)
				b.WriteSlice([]byte("abc"))
				b.WriteSlice([]byte("defgh"))
				b.WriteSlice([]byte("ijklmnop"))
				return b
			},
			wantOffsets: []int{
				headerSize,
				headerSize + headerSize + 3,
				headerSize + headerSize + 3 + headerSize + 5,
			},
		},
		{
			name: "reset buffer has no slice offsets",
			setup: func() *Buffer {
				b := New(100)
				b.WriteSlice([]byte("data"))
				b.Reset()
				return b
			},
		},
		{
			name: "write after reset",
			setup: func() *Buffer {
				b := New(100)
				b.WriteSlice([]byte("old"))
				b.Reset()
				b.WriteSlice([]byte("new"))
				return b
			},
			wantOffsets: []int{headerSize},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := tt.setup()
			offsets := b.SliceOffsets()

			if len(offsets) != len(tt.wantOffsets) {
				t.Errorf("offsets len = %d, want %d", len(offsets), len(tt.wantOffsets))
				return
			}
			for i := range tt.wantOffsets {
				if offsets[i] != tt.wantOffsets[i] {
					t.Errorf("offsets[%d] = %d, want %d", i, offsets[i], tt.wantOffsets[i])
				}
			}
		})
	}
}

func TestSliceOffsets_VerifyWithSlice(t *testing.T) {
	// Verify that offsets returned by SliceOffsets can be used with Slice()
	b := New(200)
	testData := [][]byte{
		[]byte("first"),
		[]byte("second"),
		[]byte("third"),
	}
	for _, d := range testData {
		b.WriteSlice(d)
	}

	offsets := b.SliceOffsets()
	if len(offsets) != len(testData) {
		t.Fatalf("offsets len = %d, want %d", len(offsets), len(testData))
	}

	for i, offset := range offsets {
		slice, nextOffset := b.Slice(offset)
		if !bytes.Equal(slice, testData[i]) {
			t.Errorf("Slice(%d) = %q, want %q", offset, slice, testData[i])
		}
		wantNextOffset := -1
		if i+1 < len(offsets) {
			wantNextOffset = offsets[i+1]
		}
		if nextOffset != wantNextOffset {
			t.Errorf("Slice(%d) next offset = %d, want %d", offset, nextOffset, wantNextOffset)
		}
	}
}
