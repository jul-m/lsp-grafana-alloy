package lsp

import (
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func lineExists(text string, line int) bool {
	if line < 0 {
		return false
	}
	if line == 0 {
		return true
	}

	currentLine := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			currentLine++
			if currentLine == line {
				return true
			}
		}
	}

	return false
}

func lastLineIndex(text string) int {
	last := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			last++
		}
	}
	return last
}

func lineBounds(text string, line int) (int, int, bool) {
	if !lineExists(text, line) {
		return 0, 0, false
	}

	start := protocol.Position{Line: uint32(line), Character: 0}.IndexIn(text)
	if start < 0 || start > len(text) {
		return 0, 0, false
	}

	end := start
	for end < len(text) && text[end] != '\n' {
		end++
	}

	return start, end, true
}

func indexForPosition(text string, line, character int) (int, bool) {
	if line < 0 || !lineExists(text, line) {
		return 0, false
	}
	if character < 0 {
		character = 0
	}

	start, end, ok := lineBounds(text, line)
	if !ok {
		return 0, false
	}

	idx := protocol.Position{Line: uint32(line), Character: uint32(character)}.IndexIn(text)
	if idx < start {
		idx = start
	}
	if idx > end {
		idx = end
	}

	return idx, true
}

func rangeIndexesInText(text string, r protocol.Range) (int, int, bool) {
	if int(r.End.Line) < int(r.Start.Line) {
		return 0, 0, false
	}

	start, ok := indexForPosition(text, int(r.Start.Line), int(r.Start.Character))
	if !ok {
		return 0, 0, false
	}
	end, ok := indexForPosition(text, int(r.End.Line), int(r.End.Character))
	if !ok {
		return 0, 0, false
	}
	if start > end || start < 0 || end > len(text) {
		return 0, 0, false
	}

	return start, end, true
}

func lineAndByteCharacterForIndex(text string, index int) (int, int, bool) {
	if index < 0 || index > len(text) {
		return 0, 0, false
	}

	line := 0
	lineStart := 0
	for i := 0; i < index; i++ {
		if text[i] == '\n' {
			line++
			lineStart = i + 1
		}
	}

	return line, index - lineStart, true
}

func positionForIndex(text string, index int) (protocol.Position, bool) {
	line, byteCharacter, ok := lineAndByteCharacterForIndex(text, index)
	if !ok {
		return protocol.Position{}, false
	}

	character, ok := lspCharacterForLineByteOffset(text, line, byteCharacter)
	if !ok {
		return protocol.Position{}, false
	}

	return protocol.Position{Line: uint32(line), Character: character}, true
}

func lspCharacterForLineByteOffset(text string, line, byteOffset int) (uint32, bool) {
	start, end, ok := lineBounds(text, line)
	if !ok {
		return 0, false
	}

	target := start + byteOffset
	if target < start || target > end {
		return 0, false
	}

	lo := uint32(0)
	hi := uint32(end - start)
	for lo <= hi {
		mid := lo + (hi-lo)/2
		offset := protocol.Position{Line: uint32(line), Character: mid}.IndexIn(text)
		if offset == target {
			return mid, true
		}
		if offset < target {
			lo = mid + 1
			continue
		}
		if mid == 0 {
			break
		}
		hi = mid - 1
	}

	return 0, false
}
