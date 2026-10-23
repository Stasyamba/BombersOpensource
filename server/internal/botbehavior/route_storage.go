package botbehavior

const routeFirstChunk = 32
const routeChunk = 256

// Blocks grow with actual labels; no maximum-mask reservation or state cutoff.
// Parent indices retain their original global append order. Only the completed
// result is materialized into the existing immutable contiguous consumer view.
type routeBuffer struct {
	first      []routeNode
	chunks     [][]routeNode
	length     int
	legacy     []routeNode
	legacyMode bool
}

func (buffer *routeBuffer) append(node routeNode) {
	if buffer.legacyMode {
		buffer.legacy = append(buffer.legacy, node)
		buffer.length++
		return
	}
	if buffer.length < routeFirstChunk {
		if buffer.first == nil {
			buffer.first = make([]routeNode, routeFirstChunk)
		}
		buffer.first[buffer.length] = node
	} else {
		offset := buffer.length - routeFirstChunk
		block, slot := offset/routeChunk, offset%routeChunk
		if block == len(buffer.chunks) {
			buffer.chunks = append(buffer.chunks, make([]routeNode, routeChunk))
		}
		buffer.chunks[block][slot] = node
	}
	buffer.length++
}

func (buffer *routeBuffer) at(index int) routeNode {
	if buffer.legacyMode {
		return buffer.legacy[index]
	}
	if index < routeFirstChunk {
		return buffer.first[index]
	}
	offset := index - routeFirstChunk
	return buffer.chunks[offset/routeChunk][offset%routeChunk]
}

func (buffer *routeBuffer) result() []routeNode {
	if buffer.legacyMode {
		return buffer.legacy
	}
	if buffer.length <= routeFirstChunk {
		return buffer.first[:buffer.length]
	}
	out := make([]routeNode, buffer.length)
	n := copy(out, buffer.first)
	for _, block := range buffer.chunks {
		n += copy(out[n:], block)
	}
	return out
}

type routeStateKey struct {
	cell Cell
	mask uint64
}
type routeSeen struct {
	compact    map[uint64]struct{}
	fallback   map[routeStateKey]struct{}
	legacyMode bool
	width      int
	height     int
	pages      [][]uint64
}

// Small public rectangles admit an exact cell index. These bounds select a
// representation only: every other cell/mask still uses the exact maps below.
// Pages are allocated only for masks actually inserted, never for all subsets.
func newRouteSeen(tiles map[Cell]string, legacy bool) routeSeen {
	seen := routeSeen{legacyMode: legacy}
	if legacy || len(tiles) == 0 {
		return seen
	}
	for cell := range tiles {
		if cell.X < 0 || cell.Y < 0 || cell.X >= 4096 || cell.Y >= 4096 {
			return routeSeen{}
		}
		seen.width = max(seen.width, cell.X+1)
		seen.height = max(seen.height, cell.Y+1)
	}
	if seen.width > 4096/seen.height {
		seen.width, seen.height = 0, 0
	}
	return seen
}

func (seen *routeSeen) bitmapIndex(key routeStateKey) (int, bool) {
	if seen.legacyMode || seen.width == 0 || key.mask > 255 || key.cell.X < 0 || key.cell.X >= seen.width || key.cell.Y < 0 || key.cell.Y >= seen.height {
		return 0, false
	}
	return key.cell.Y*seen.width + key.cell.X, true
}

// The representation is bijective only inside these bit widths. All sparse,
// negative/large coordinates and high masks retain the exact original tuple.
func packedRouteKey(key routeStateKey) (uint64, bool) {
	if key.cell.X < 0 || key.cell.Y < 0 || key.cell.X > 65535 || key.cell.Y > 65535 || key.mask>>32 != 0 {
		return 0, false
	}
	return uint64(key.cell.X) | uint64(key.cell.Y)<<16 | key.mask<<32, true
}

func (seen *routeSeen) contains(key routeStateKey) bool {
	if index, ok := seen.bitmapIndex(key); ok {
		return key.mask < uint64(len(seen.pages)) && seen.pages[key.mask] != nil && seen.pages[key.mask][index/64]&(uint64(1)<<uint(index%64)) != 0
	}
	if packed, ok := packedRouteKey(key); ok && !seen.legacyMode {
		_, found := seen.compact[packed]
		return found
	}
	_, found := seen.fallback[key]
	return found
}
func (seen *routeSeen) add(key routeStateKey) {
	if index, ok := seen.bitmapIndex(key); ok {
		for len(seen.pages) <= int(key.mask) {
			seen.pages = append(seen.pages, nil)
		}
		if seen.pages[key.mask] == nil {
			seen.pages[key.mask] = make([]uint64, (seen.width*seen.height+63)/64)
		}
		seen.pages[key.mask][index/64] |= uint64(1) << uint(index%64)
		return
	}
	if packed, ok := packedRouteKey(key); ok && !seen.legacyMode {
		if seen.compact == nil {
			seen.compact = map[uint64]struct{}{}
		}
		seen.compact[packed] = struct{}{}
	} else {
		if seen.fallback == nil {
			seen.fallback = map[routeStateKey]struct{}{}
		}
		seen.fallback[key] = struct{}{}
	}
}
