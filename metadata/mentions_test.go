package metadata

import (
	"reflect"
	"strings"
	"testing"
)

func TestMentions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"plain", "Please ask @coding-agent to look.", []string{"coding-agent"}},
		{"case is folded", "Ask @Coding-Agent.", []string{"coding-agent"}},
		{"several are sorted and unique", "@wilbur and @keenan and @wilbur", []string{"keenan", "wilbur"}},
		{"email is not a mention", "mail me at user@example.com", nil},
		{"url is not a mention", "see https://example.test/@coding-agent", nil},
		{"escaped is not a mention", `write \@coding-agent literally`, nil},
		{"inline code is not a mention", "use `@coding-agent` in a sample", nil},
		{"fenced code is not a mention", "```\n@coding-agent\n```\n", nil},
		{"fence with language is not a mention", "~~~yaml\n# @coding-agent\n~~~\n", nil},
		{"too short", "hello @a", nil},
		{"longest valid", "hello @" + strings.Repeat("a", 32), []string{strings.Repeat("a", 32)}},
		{"too long", "hello @" + strings.Repeat("a", 33), nil},
		{"punctuation after", "thanks @keenan!", []string{"keenan"}},
		{"start of line", "@coding-agent please", []string{"coding-agent"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := Mentions(tc.body); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Mentions(%q) = %v, want %v", tc.body, got, tc.want)
			}
		})
	}
}

func TestMentionsAreBounded(t *testing.T) {
	t.Parallel()
	var body strings.Builder
	for i := 0; i < MaxMentions+5; i++ {
		body.WriteString("@agent")
		body.WriteString(string(rune('a' + i%26)))
		body.WriteString(" ")
	}
	if got := Mentions(body.String()); len(got) > MaxMentions {
		t.Fatalf("Mentions returned %d names, limit %d", len(got), MaxMentions)
	}
}
