package domain_category

import "testing"

func TestInputValid(t *testing.T) {
	s := func(v string) *string { return &v }
	cases := []struct {
		name string
		in   input
		ok   bool
	}{
		{"fine", input{Name: s("  Pets "), IconSet: s("Ionicons"), IconName: s("paw"), IconColor: s("#FF7043")}, true},
		{"empty name", input{Name: s("   ")}, false},
		{"long name", input{Name: s("12345678901234567890123456789012")}, false},
		{"bad set", input{IconSet: s("Other")}, false},
		{"bad color", input{IconColor: s("red")}, false},
		{"bad icon", input{IconName: s("Paw Print")}, false},
		{"emoji", input{Emoji: s("🐶")}, true},
		{"emoji sequence", input{Emoji: s("👨‍👩‍👧")}, true},
		{"clear emoji", input{Emoji: s("")}, true},
		{"text as emoji", input{Emoji: s("abc")}, false},
		{"too many", input{Emoji: s("🐶🐶🐶🐶🐶🐶🐶🐶🐶")}, false},
	}
	for _, c := range cases {
		if got := c.in.valid() == ""; got != c.ok {
			t.Errorf("%s: valid=%v want %v", c.name, got, c.ok)
		}
	}
}
