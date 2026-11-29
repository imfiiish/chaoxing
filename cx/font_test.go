package cx

import (
	"os"
	"testing"

	"golang.org/x/image/font/sfnt"
)

// The fixture fonts below were captured from real chapter quizzes of the
// 形势与政策 course. Their glyphs are the Source Han Sans outlines of the real
// characters, remapped onto rare code points.
func readTestFont(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDecodeWorkFont(t *testing.T) {
	want := map[rune]rune{
		'夨': '和', '夬': '茬', '夯': '一', '夰': '中', '夲': '能', '夳': '共',
		'夵': '不', '夶': '自', '夻': '身', '夼': '进', '夽': '国', '夾': '产',
		'夿': '党', '奀': '领', '奃': '著', '奄': '年', '奅': '性', '奆': '本',
		'奊': '划', '奌': '规', '奍': '学', '奐': '制', '奒': '民', '奓': '人',
		'奘': '的', '奙': '正', '奚': '以', '奛': '确', '奜': '有', '奝': '表',
		'奞': '开', '奟': '放', '奡': '得', '奢': '改', '奣': '时', '奤': '主',
		'奦': '会', '奧': '命', '奨': '五', '奩': '显', '奪': '社', '奫': '到',
		'奯': '编', '奰': '治', '妸': '家', '楱': '宗',
	}
	dec, err := decodeWorkFontBytes(readTestFont(t, "cxsecret-quiz.ttf"))
	if err != nil {
		if _, ferr := refFonts(); ferr != nil {
			t.Skipf("no reference CJK font installed: %v", ferr)
		}
		t.Fatal(err)
	}
	if dec.missing != 0 {
		t.Errorf("missing = %d, want 0", dec.missing)
	}
	for fake, real := range want {
		got, ok := dec.mapping[fake]
		if !ok {
			t.Errorf("%c (U+%04X) was not decoded", fake, fake)
			continue
		}
		if got != real {
			t.Errorf("%c decoded as %c, want %c", fake, got, real)
		}
	}
}

func TestDecodeWorkFontWOFF(t *testing.T) {
	ttf, err := decodeWorkFontBytes(readTestFont(t, "cxsecret-quiz.ttf"))
	if err != nil {
		t.Skipf("decoder unavailable: %v", err)
	}
	woff, err := decodeWorkFontBytes(readTestFont(t, "cxsecret-quiz.woff"))
	if err != nil {
		t.Fatalf("woff: %v", err)
	}
	if len(woff.mapping) != len(ttf.mapping) {
		t.Fatalf("woff mapping size %d, ttf %d", len(woff.mapping), len(ttf.mapping))
	}
	for fake, real := range ttf.mapping {
		if woff.mapping[fake] != real {
			t.Errorf("%c: woff %c != ttf %c", fake, woff.mapping[fake], real)
		}
	}
}

func TestDecodeWorkFontEnglish(t *testing.T) {
	// This quiz only obfuscates the Chinese instruction, the English body is
	// plain text; both must survive decoding.
	dec, err := decodeWorkFontBytes(readTestFont(t, "cxsecret-en.ttf"))
	if err != nil {
		if _, ferr := refFonts(); ferr != nil {
			t.Skipf("no reference CJK font installed: %v", ferr)
		}
		t.Fatal(err)
	}
	got := translateWorkFont(dec.mapping, "捰琚捩，捬择捯捪的单词捭。Career planning")
	want := "听音频，选择正确的单词空。Career planning"
	if got != want {
		t.Fatalf("decoded %q, want %q", got, want)
	}
}

func TestUnwrapWOFF(t *testing.T) {
	raw := readTestFont(t, "cxsecret-quiz.woff")
	out, err := unwrapWOFF(raw)
	if err != nil {
		t.Fatal(err)
	}
	if string(out[:4]) == "wOFF" {
		t.Fatal("woff was not unwrapped")
	}
	f, err := sfnt.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !hasGlyph(f, '夨') {
		t.Fatal("unwrapped font lost its glyphs")
	}
}

func TestTranslateWorkFont(t *testing.T) {
	m := map[rune]rune{'夰': '中', '夳': '共'}
	if got := translateWorkFont(m, "夰国夳产党"); got != "中国共产党" {
		t.Fatalf("got %q", got)
	}
	if got := translateWorkFont(nil, "中国共产党"); got != "中国共产党" {
		t.Fatalf("got %q", got)
	}
}
