package plan

import (
	"reflect"
	"testing"
)

func TestCommands(t *testing.T) {
	cases := []struct {
		name, code string
		want       []Command
	}{
		{"one per line", "echo a\necho b\n", []Command{{"echo a", 1, 1}, {"echo b", 2, 2}}},
		{"comments are not commands", "# set up\ncurl -s x \\\n  -d y\n", []Command{{"curl -s x \\\n  -d y", 2, 3}}},
		{"heredoc body belongs to its command", "cat > f <<'EOF'\nhi\nEOF\necho done\n",
			[]Command{{"cat > f <<'EOF'\nhi\nEOF", 1, 3}, {"echo done", 4, 4}}},
		{"compound commands stay whole", "for i in 1 2; do\n  echo $i\ndone\n", []Command{{"for i in 1 2; do\n  echo $i\ndone", 1, 3}}},
		{"commands sharing a line merge", "a; b\nc\n", []Command{{"a; b", 1, 1}, {"c", 2, 2}}},
		{"blank lines between", "a\n\n\nb\n", []Command{{"a", 1, 1}, {"b", 4, 4}}},
		{"unparseable: the whole block", "if then (\necho x\n", []Command{{"if then (\necho x", 1, 2}}},
		{"empty", "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Commands(c.code); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got  %#v\nwant %#v", got, c.want)
			}
		})
	}
}
