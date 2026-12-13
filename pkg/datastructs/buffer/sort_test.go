package buffer

import (
	"bytes"
	"sort"
	"testing"
)

func ascendingLess(left, right []byte) bool {
	return bytes.Compare(left, right) < 0
}

func descendingLess(left, right []byte) bool {
	return bytes.Compare(left, right) > 0
}

func sortedCopy(values [][]byte, less func(left, right []byte) bool) [][]byte {
	result := make([][]byte, len(values))
	for i, value := range values {
		result[i] = append([]byte(nil), value...)
	}
	sort.Slice(result, func(i, j int) bool { return less(result[i], result[j]) })
	return result
}

func TestSortSlice(t *testing.T) {
	tests := []struct {
		name  string
		input [][]byte
		less  func(left, right []byte) bool
		want  [][]byte
	}{
		{
			name:  "sorts in ascending order",
			input: [][]byte{[]byte("c"), []byte("a"), []byte("b")},
			less:  ascendingLess,
			want:  [][]byte{[]byte("a"), []byte("b"), []byte("c")},
		},
		{
			name:  "sorts in descending order",
			input: [][]byte{[]byte("a"), []byte("b"), []byte("c")},
			less:  descendingLess,
			want:  [][]byte{[]byte("c"), []byte("b"), []byte("a")},
		},
		{
			name:  "keeps already sorted values",
			input: [][]byte{[]byte("a"), []byte("b"), []byte("c")},
			less:  ascendingLess,
			want:  [][]byte{[]byte("a"), []byte("b"), []byte("c")},
		},
		{
			name:  "sorts byte values",
			input: [][]byte{{3}, {1}, {2}},
			less:  ascendingLess,
			want:  [][]byte{{1}, {2}, {3}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			buffer := New(1024)
			writeTestSlices(buffer, test.input)

			buffer.SortSlice(test.less)

			requireSlicesEqual(t, readAllSlices(t, buffer), test.want)
		})
	}
}

func TestSortSliceLeavesEmptyAndSingleItemBuffersValid(t *testing.T) {
	t.Run("empty buffer", func(t *testing.T) {
		buffer := New(1024)
		buffer.SortSlice(ascendingLess)
		requireSlicesEqual(t, readAllSlices(t, buffer), nil)
	})

	t.Run("single item", func(t *testing.T) {
		buffer := New(1024)
		buffer.WriteSlice([]byte("only"))
		buffer.SortSlice(ascendingLess)
		requireSlicesEqual(t, readAllSlices(t, buffer), [][]byte{[]byte("only")})
	})
}

func TestSortSliceAcrossChunks(t *testing.T) {
	count := 2*sortChunkSize + 1
	input := make([][]byte, count)
	for i := range input {
		value := uint16(count - i)
		input[i] = []byte{byte(value >> 8), byte(value)}
	}
	want := sortedCopy(input, ascendingLess)

	buffer := New(1024)
	writeTestSlices(buffer, input)
	buffer.SortSlice(ascendingLess)

	requireSlicesEqual(t, readAllSlices(t, buffer), want)
}

func TestSortSliceBetween(t *testing.T) {
	tests := []struct {
		name      string
		input     [][]byte
		startItem int // zero-based index of the first item to sort
		endItem   int // exclusive boundary; len(input) means the end of the buffer
		want      [][]byte
	}{
		{
			name:      "sorts the entire buffer",
			input:     [][]byte{[]byte("c"), []byte("a"), []byte("b")},
			startItem: 0,
			endItem:   3,
			want:      [][]byte{[]byte("a"), []byte("b"), []byte("c")},
		},
		{
			name:      "sorts only the middle items",
			input:     [][]byte{[]byte("d"), []byte("c"), []byte("b"), []byte("a")},
			startItem: 1,
			endItem:   3,
			want:      [][]byte{[]byte("d"), []byte("b"), []byte("c"), []byte("a")},
		},
		{
			name:      "sorts the prefix",
			input:     [][]byte{[]byte("b"), []byte("a"), []byte("c"), []byte("d")},
			startItem: 0,
			endItem:   2,
			want:      [][]byte{[]byte("a"), []byte("b"), []byte("c"), []byte("d")},
		},
		{
			name:      "sorts the suffix",
			input:     [][]byte{[]byte("a"), []byte("b"), []byte("d"), []byte("c")},
			startItem: 2,
			endItem:   4,
			want:      [][]byte{[]byte("a"), []byte("b"), []byte("c"), []byte("d")},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			buffer := New(1024)
			writeTestSlices(buffer, test.input)
			offsets := buffer.SliceOffsets()

			start := offsets[test.startItem]
			end := buffer.Len()
			if test.endItem < len(offsets) {
				end = offsets[test.endItem]
			}
			buffer.SortSliceBetween(start, end, ascendingLess)

			requireSlicesEqual(t, readAllSlices(t, buffer), test.want)
		})
	}
}

func TestSortSliceBetweenDoesNothingForEmptyRange(t *testing.T) {
	input := [][]byte{[]byte("c"), []byte("a"), []byte("b")}
	tests := []struct {
		name  string
		start int
		end   int
	}{
		{name: "start equals end", start: 100, end: 100},
		{name: "start exceeds end", start: 200, end: 100},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			buffer := New(1024)
			writeTestSlices(buffer, input)

			buffer.SortSliceBetween(test.start, test.end, ascendingLess)

			requireSlicesEqual(t, readAllSlices(t, buffer), input)
		})
	}
}

func TestSortSliceBetweenAcrossChunks(t *testing.T) {
	count := 2*sortChunkSize + 1
	input := make([][]byte, count)
	for i := range input {
		value := uint16(count - i)
		input[i] = []byte{byte(value >> 8), byte(value)}
	}
	want := sortedCopy(input, ascendingLess)

	buffer := New(1024)
	writeTestSlices(buffer, input)
	buffer.SortSliceBetween(buffer.StartOffset(), buffer.Len(), ascendingLess)

	requireSlicesEqual(t, readAllSlices(t, buffer), want)
}

func TestSortSliceBetweenRejectsZeroStartOffset(t *testing.T) {
	buffer := New(1024)
	buffer.WriteSlice([]byte("value"))

	assertPanics(t, func() {
		buffer.SortSliceBetween(0, buffer.Len(), ascendingLess)
	})
}

func TestSortSliceOrdersVariableLengthValues(t *testing.T) {
	input := [][]byte{
		[]byte("longer string"),
		[]byte("a"),
		[]byte("medium"),
		[]byte("bb"),
	}
	want := [][]byte{
		[]byte("a"),
		[]byte("bb"),
		[]byte("longer string"),
		[]byte("medium"),
	}

	buffer := New(1024)
	writeTestSlices(buffer, input)
	buffer.SortSlice(ascendingLess)

	requireSlicesEqual(t, readAllSlices(t, buffer), want)
}

func TestSortSliceCanChangeOrderAcrossCalls(t *testing.T) {
	buffer := New(1024)
	writeTestSlices(buffer, [][]byte{[]byte("c"), []byte("a"), []byte("b")})

	buffer.SortSlice(ascendingLess)
	requireSlicesEqual(t, readAllSlices(t, buffer), [][]byte{[]byte("a"), []byte("b"), []byte("c")})

	buffer.SortSlice(descendingLess)
	requireSlicesEqual(t, readAllSlices(t, buffer), [][]byte{[]byte("c"), []byte("b"), []byte("a")})
}
