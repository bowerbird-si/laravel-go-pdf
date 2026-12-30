package pdf

import (
	"os"
	"strings"
	"testing"
)

func TestVersionMatchesRelease(t *testing.T) {
	data, err := os.ReadFile("CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "## [") || !strings.Contains(line, "] - ") {
			continue
		}
		if !strings.HasPrefix(line, "## ["+Version+"] - ") {
			t.Fatalf("Version = %q, latest release is %s", Version, line)
		}
		return
	}
	t.Fatal("no dated release in CHANGELOG.md")
}

func TestPreformattedLineBreaks(t *testing.T) {
	for input, want := range map[string]string{
		"<pre>\nx</pre>":                       "x",
		"<pre><caption>\nx</pre>":              "\nx",
		"<PRE><TD>\r\n<b>y</b></td>z</PRE>":    "\nyz",
		"<listing><tr><th>&#10;x</listing>":    "\nx",
		"<pre><caption>\n\nx</pre>":            "\n\nx",
		"<pre><b>\nx</b></pre>":                "\nx",
		"<pre><!--caption-->\nx</pre>":         "\nx",
		"<pre><caption>x\ny</pre>":             "x\ny",
		"<pre><td>\nx</pre><pre><th>\ny</pre>": "\nx\ny",
	} {
		tree, err := parseHTML(input, DefaultResourceLimits(), false)
		if err != nil {
			t.Fatal(err)
		}
		if got := tree.textContent(tree.bodyOrRoot()); got != want {
			t.Errorf("%q: got %q, want %q", input, got, want)
		}
	}
}
