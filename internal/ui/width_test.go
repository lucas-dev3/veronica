package ui

import "testing"

func TestStableWidth(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain text", "texto normal ✔️ ⚠️ ❤️ ➡️ ✅", "texto normal ✔️ ⚠️ ❤️ ➡️ ✅"},
		{"keycap digit", "1️⃣", "1⃣"},
		{"keycap hash and star", "#️⃣ *️⃣ 0️⃣ 9️⃣", "#⃣ *⃣ 0⃣ 9⃣"},
		{"keycap in a sentence", "Passos: 1️⃣ um, 2️⃣ dois", "Passos: 1⃣ um, 2⃣ dois"},
		{"keycap without the selector is kept", "1⃣", "1⃣"},
		{"selector after a letter is kept", "a️⃣", "a️⃣"},
		{"family", "👨‍👩‍👧‍👦", "👨👩👧👦"},
		{"technologist", "👨‍💻", "👨💻"},
		{"selector before the joiner", "❤️‍🔥", "❤️🔥"},
		{"kiss with selector", "👩‍❤️‍💋‍👨", "👩❤️💋👨"},
		{"skin tone before the joiner", "🧑🏽‍💻", "🧑🏽💻"},
		{"rainbow flag", "🏳️‍🌈", "🏳️🌈"},
		{"joiner between letters is kept", "a‍b", "a‍b"},
		{"indic conjunct is kept", "क्‍ष", "क्‍ष"},
		{"joiner at the edges is kept", "‍👨 👨‍", "‍👨 👨‍"},
		{"joiner after an emoji before text is kept", "👨‍x", "👨‍x"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StableWidth(tt.in); got != tt.want {
				t.Errorf("StableWidth(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if again := StableWidth(StableWidth(tt.in)); again != StableWidth(tt.in) {
				t.Errorf("not idempotent: %q then %q", StableWidth(tt.in), again)
			}
		})
	}
}

// SafeText is the one door of external text to the screen, so it applies it.
func TestSafeText_StabilizesWidth(t *testing.T) {
	if got := SafeText("1️⃣ \x1b[2J 👨‍👩‍👧‍👦"); got != "1⃣ \\x1b[2J 👨👩👧👦" {
		t.Errorf("SafeText = %q", got)
	}
}
