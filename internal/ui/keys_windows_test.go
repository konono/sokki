//go:build windows

package ui

import "testing"

func TestConsoleKey(t *testing.T) {
	cases := []struct {
		vk, ch uint16
		want   Key
	}{
		{vkUp, 0, KeyUp},
		{vkDown, 0, KeyDown},
		{vkPrior, 0, KeyPageUp},
		{vkNext, 0, KeyPageDown},
		{vkHome, 0, KeyHome},
		{vkEnd, 0, KeyEnd},
		{vkTab, '\t', KeyFocusNext},
		{'J', 'j', KeyDown},
		{'K', 'k', KeyUp},
		{'G', 'G', KeyEnd},
		{' ', ' ', KeyPageDown},
		{'D', 0x04, KeyHalfDown},
		{'U', 0x15, KeyHalfUp},
		{'X', 'x', KeyNone},
		{0x10, 0, KeyNone}, // Shift 単独
	}
	for _, c := range cases {
		if got := consoleKey(c.vk, c.ch); got != c.want {
			t.Errorf("consoleKey(%#x, %q) = %v, want %v", c.vk, rune(c.ch), got, c.want)
		}
	}
}
