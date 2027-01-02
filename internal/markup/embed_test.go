package markup

import "testing"

func TestEmbeds(t *testing.T) {
	r, err := Render(t.Context(), "a <div class=\"message_embed\">\n\n`<div class=\"message_embed\">` https://example.com/a", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if WithoutEmbeds(r.HTML) != r.HTML {
		t.Errorf("a message wrote the beginning of a preview: %s", r.HTML)
	}
	e := Embed{Address: `https://example.com/"><script>`, Title: `<b>"x"`, Description: "a & b"}
	if got := WithoutEmbeds(r.HTML + e.HTML() + e.HTML()); got != r.HTML {
		t.Errorf("without previews: %s", got)
	}
	want := `<div class="message_embed"><a style="background-image: url(&quot;/external_content/none&quot;)" href="https://example.com/&#34;&gt;&lt;script&gt;" class="message_embed_image"></a><div class="data-container"><div class="message_embed_title"><a href="https://example.com/&#34;&gt;&lt;script&gt;" title="&lt;b&gt;&#34;x&#34;">&lt;b&gt;&#34;x&#34;</a></div><div class="message_embed_description">a &amp; b</div></div></div>`
	if got := e.HTML(); got != want {
		t.Errorf("a preview is %s", got)
	}
}
