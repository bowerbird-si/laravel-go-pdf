package pdf

import "testing"

func TestVersionCompatibility(t *testing.T) {
	if Version != "0.5.0" {
		t.Fatalf("Version = %q, want the retained value 0.5.0", Version)
	}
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
