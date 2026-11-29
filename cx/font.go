package cx

// Chapter quizzes are rendered with an embedded subset font named
// `font-cxsecret`: every character of the question text is replaced by a rare
// one (夨, 夰, 夳, 夯 ...) and the @font-face maps those fake code points to the
// glyphs of the real characters. Copying the page therefore yields garbage like
// "夰国夳产党" while the screen shows "中国共产党".
//
// The subset font is built from Adobe Source Han Sans (the same outlines as
// Noto Sans CJK), so each fake glyph can be identified by rasterising it and
// comparing it against a reference CJK font installed on this machine. The
// reference glyph bitmaps are produced once per process and cached in memory.

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

const (
	// Glyphs are rasterised on a square canvas with a fixed em size and a fixed
	// origin, i.e. no per-glyph normalisation: both fonts share the Source Han
	// Sans design, so identical characters land on identical pixels.
	glyphCanvas  = 64
	glyphPPEM    = 48
	glyphOriginX = 8
	glyphOriginY = 56

	// A cheap 8x8 thumbnail is compared against every reference glyph first,
	// only the best few candidates are then rasterised at full resolution.
	coarseGrid = 8
	coarseTop  = 40

	// A glyph is accepted when it is close to the best candidate and clearly
	// better than the runner-up (the runner-up distance of a correct match is
	// usually 5-20x larger).
	matchMaxDist = 0.05
	matchMargin  = 0.65
)

// ------------------------------------------------------------------ decoding

// workFontDecoding is the result of decoding one font-cxsecret font.
type workFontDecoding struct {
	mapping map[rune]rune
	missing int // subset glyphs that could not be identified
}

var (
	workFontMu    sync.Mutex
	workFontCache = map[[32]byte]*workFontDecoding{}
)

// decodeWorkFont downloads/decodes the subset font referenced by the page,
// matches its glyphs against a reference CJK font and returns fake→real runes.
func (c *Client) decodeWorkFont(fontURL string) (*workFontDecoding, error) {
	raw, err := c.workFontData(fontURL)
	if err != nil {
		return nil, err
	}
	return decodeWorkFontBytes(raw)
}

// decodeWorkFontBytes decodes a raw subset font, caching by content hash.
func decodeWorkFontBytes(raw []byte) (*workFontDecoding, error) {
	if len(raw) == 0 {
		return nil, errors.New("字体数据为空")
	}
	key := sha256.Sum256(raw)
	workFontMu.Lock()
	cached, ok := workFontCache[key]
	workFontMu.Unlock()
	if ok {
		return cached, nil
	}

	sfntData, err := unwrapWOFF(raw)
	if err != nil {
		return nil, err
	}
	sub, err := sfnt.Parse(sfntData)
	if err != nil {
		return nil, fmt.Errorf("字体解析失败: %w", err)
	}
	runes := fontRunes(sub)
	if len(runes) == 0 {
		return nil, errors.New("字体中没有可解码的字符")
	}
	mapping, missing, err := matchGlyphs(sub, runes)
	if err != nil {
		return nil, err
	}
	if len(mapping) == 0 {
		return nil, errors.New("未能识别字体中的任何字符")
	}
	dec := &workFontDecoding{mapping: mapping, missing: missing}
	workFontMu.Lock()
	workFontCache[key] = dec
	workFontMu.Unlock()
	return dec, nil
}

// workFontData returns the raw font bytes behind an @font-face src, which is
// either an inline data: URI or a URL served by Chaoxing.
func (c *Client) workFontData(u string) ([]byte, error) {
	u = strings.TrimSpace(u)
	if u == "" {
		return nil, errors.New("缺少字体地址")
	}
	if strings.HasPrefix(u, "data:") {
		comma := strings.IndexByte(u, ',')
		if comma < 0 {
			return nil, errors.New("字体 data URI 无效")
		}
		meta, payload := u[:comma], u[comma+1:]
		if !strings.Contains(meta, "base64") {
			return []byte(payload), nil
		}
		raw, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			raw, err = base64.RawStdEncoding.DecodeString(payload)
		}
		if err != nil {
			return nil, fmt.Errorf("字体 base64 解码失败: %w", err)
		}
		return raw, nil
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return nil, fmt.Errorf("不支持的字体地址: %.60s", u)
	}
	_, body, err := c.get(u, nil, "")
	return body, err
}

// ------------------------------------------------------------------- subset

// fontRunes lists the code points the subset font has a glyph for.
func fontRunes(f *sfnt.Font) []rune {
	var buf sfnt.Buffer
	out := make([]rune, 0, 64)
	for r := rune(0x20); r <= 0x2FA1F; r++ {
		gi, err := f.GlyphIndex(&buf, r)
		if err == nil && gi != 0 {
			out = append(out, r)
		}
	}
	return out
}

// -------------------------------------------------------------- glyph masks

// glyphMask rasterises one character of f onto the fixed-size canvas.
func glyphMask(f *sfnt.Font, r rune) ([]uint8, bool) {
	var buf sfnt.Buffer
	gi, err := f.GlyphIndex(&buf, r)
	if err != nil || gi == 0 {
		return nil, false
	}
	segs, err := f.LoadGlyph(&buf, gi, fixed.I(glyphPPEM), nil)
	if err != nil || len(segs) == 0 {
		return nil, false
	}
	px := func(p fixed.Point26_6) (float32, float32) {
		return float32(float64(p.X)/64 + glyphOriginX), float32(float64(p.Y)/64 + glyphOriginY)
	}
	var z vector.Rasterizer
	z.Reset(glyphCanvas, glyphCanvas)
	for _, seg := range segs {
		switch seg.Op {
		case sfnt.SegmentOpMoveTo:
			x, y := px(seg.Args[0])
			z.MoveTo(x, y)
		case sfnt.SegmentOpLineTo:
			x, y := px(seg.Args[0])
			z.LineTo(x, y)
		case sfnt.SegmentOpQuadTo:
			x1, y1 := px(seg.Args[0])
			x2, y2 := px(seg.Args[1])
			z.QuadTo(x1, y1, x2, y2)
		case sfnt.SegmentOpCubeTo:
			x1, y1 := px(seg.Args[0])
			x2, y2 := px(seg.Args[1])
			x3, y3 := px(seg.Args[2])
			z.CubeTo(x1, y1, x2, y2, x3, y3)
		}
	}
	z.ClosePath()
	mask := image.NewAlpha(image.Rect(0, 0, glyphCanvas, glyphCanvas))
	z.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	return mask.Pix, true
}

// coarseMask box-filters a full mask down to coarseGrid x coarseGrid.
func coarseMask(m []uint8) []uint8 {
	step := glyphCanvas / coarseGrid
	out := make([]uint8, coarseGrid*coarseGrid)
	for y := 0; y < coarseGrid; y++ {
		for x := 0; x < coarseGrid; x++ {
			sum := 0
			for dy := 0; dy < step; dy++ {
				row := (y*step + dy) * glyphCanvas
				for dx := 0; dx < step; dx++ {
					sum += int(m[row+x*step+dx])
				}
			}
			out[y*coarseGrid+x] = uint8(sum / (step * step))
		}
	}
	return out
}

// maskDist is the mean absolute difference of two coverage masks (0..1).
func maskDist(a, b []uint8) float64 {
	sum := 0
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		sum += d
	}
	return float64(sum) / float64(len(a)) / 255
}

// ---------------------------------------------------------------- reference

// refGlyph is one candidate character as rendered by one reference font.
// Only the coarse thumbnail is kept: the handful of candidates that survive
// the coarse pass are rasterised again at full resolution.
type refGlyph struct {
	r      rune
	font   int
	coarse []uint8
}

// glyphDB is the in-memory reference glyph set.
type glyphDB struct {
	fonts   []*sfnt.Font
	entries []refGlyph
}

var (
	primaryDBOnce sync.Once
	primaryDBVal  *glyphDB
	primaryDBErr  error

	extendedDBOnce sync.Once
	extendedDBVal  *glyphDB
	extendedDBErr  error
)

// primaryGlyphDB builds the reference glyphs for the GB 2312 pool (~6900
// characters) once per process.
func primaryGlyphDB() (*glyphDB, error) {
	primaryDBOnce.Do(func() {
		primaryDBVal, primaryDBErr = buildGlyphDB([]rune(workFontCharset))
	})
	return primaryDBVal, primaryDBErr
}

// extendedGlyphDB covers the full CJK Unified Ideographs block. It is only
// built when a page uses a character outside GB 2312, and is expensive
// (~21k characters x reference fonts).
func extendedGlyphDB() (*glyphDB, error) {
	extendedDBOnce.Do(func() {
		runes := make([]rune, 0, 21000)
		for r := rune(0x4E00); r <= 0x9FFF; r++ {
			runes = append(runes, r)
		}
		extendedDBVal, extendedDBErr = buildGlyphDB(runes)
	})
	return extendedDBVal, extendedDBErr
}

func buildGlyphDB(runes []rune) (*glyphDB, error) {
	fonts, err := refFonts()
	if err != nil {
		return nil, err
	}
	db := &glyphDB{fonts: fonts}
	for _, r := range runes {
		var seen [][]uint8
		for i, f := range fonts {
			full, ok := glyphMask(f, r)
			if !ok {
				continue
			}
			if containsMask(seen, full) {
				continue // the same glyph is shared by several regional fonts
			}
			seen = append(seen, full)
			db.entries = append(db.entries, refGlyph{r: r, font: i, coarse: coarseMask(full)})
		}
	}
	if len(db.entries) == 0 {
		return nil, errors.New("参考字体中没有任何可用字形")
	}
	return db, nil
}

func containsMask(list [][]uint8, m []uint8) bool {
	for _, other := range list {
		if bytes.Equal(other, m) {
			return true
		}
	}
	return false
}

var (
	refFontsOnce sync.Once
	refFontsVal  []*sfnt.Font
	refFontsErr  error
)

// refFonts loads every usable font of the first suitable CJK font file. The
// parsed fonts keep the font file in memory, so load them exactly once.
func refFonts() ([]*sfnt.Font, error) {
	refFontsOnce.Do(func() {
		refFontsVal, refFontsErr = loadRefFonts()
	})
	return refFontsVal, refFontsErr
}

func loadRefFonts() ([]*sfnt.Font, error) {
	if p := strings.TrimSpace(os.Getenv("CX_CXSECRET_FONT")); p != "" {
		fonts, err := loadCJKFonts(p)
		if err != nil {
			return nil, fmt.Errorf("CX_CXSECRET_FONT=%s: %w", p, err)
		}
		return fonts, nil
	}
	for _, p := range refFontPaths() {
		fonts, err := loadCJKFonts(p)
		if err == nil {
			return fonts, nil
		}
	}
	return nil, errors.New("未找到参考中文字体（需要 Noto Sans CJK / 思源黑体，可用 CX_CXSECRET_FONT 指定）")
}

func loadCJKFonts(path string) ([]*sfnt.Font, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	sfntData, err := unwrapWOFF(raw)
	if err != nil {
		return nil, err
	}
	var fonts []*sfnt.Font
	if single, err := sfnt.Parse(sfntData); err == nil {
		fonts = []*sfnt.Font{single}
	} else {
		coll, err := sfnt.ParseCollection(sfntData)
		if err != nil {
			return nil, err
		}
		var nameBuf sfnt.Buffer
		for i := 0; i < coll.NumFonts(); i++ {
			f, err := coll.Font(i)
			if err != nil {
				continue
			}
			name, _ := f.Name(&nameBuf, sfnt.NameIDFamily)
			if strings.Contains(name, "Mono") {
				continue
			}
			fonts = append(fonts, f)
		}
	}
	usable := fonts[:0]
	for _, f := range fonts {
		if hasGlyph(f, '中') && hasGlyph(f, '国') {
			usable = append(usable, f)
		}
	}
	if len(usable) == 0 {
		return nil, errors.New("字体不包含中文字形")
	}
	return usable, nil
}

func hasGlyph(f *sfnt.Font, r rune) bool {
	var buf sfnt.Buffer
	gi, err := f.GlyphIndex(&buf, r)
	return err == nil && gi != 0
}

// refFontPaths lists candidate reference fonts, best match first. Chaoxing
// subsets Source Han Sans *Normal* (weight 350), so the DemiLight cuts of
// Noto Sans CJK are preferred; the regular weight also works.
func refFontPaths() []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	home, _ := os.UserHomeDir()
	preferred := []string{
		"/usr/share/fonts/noto-cjk/NotoSansCJK-DemiLight.ttc",
		"/usr/share/fonts/noto-cjk/NotoSansCJK-Light.ttc",
		"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/opentype/source-han-sans/SourceHanSansSC-Regular.otf",
		filepath.Join(home, ".local/share/fonts/NotoSansCJK-Regular.ttc"),
		filepath.Join(home, ".fonts/NotoSansCJK-Regular.ttc"),
		"/System/Library/Fonts/PingFang.ttc",
	}
	for _, p := range preferred {
		add(p)
	}
	dirs := []string{
		"/usr/share/fonts",
		"/usr/local/share/fonts",
		filepath.Join(home, ".local/share/fonts"),
		filepath.Join(home, ".fonts"),
		"/System/Library/Fonts",
		"/Library/Fonts",
	}
	if win := os.Getenv("WINDIR"); win != "" {
		dirs = append(dirs, filepath.Join(win, "Fonts"))
	}
	var found []string
	for _, dir := range dirs {
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			base := strings.ToLower(d.Name())
			if !strings.HasSuffix(base, ".ttc") && !strings.HasSuffix(base, ".otf") && !strings.HasSuffix(base, ".ttf") {
				return nil
			}
			if !strings.Contains(base, "notosanscjk") && !strings.Contains(base, "sourcehansans") &&
				!strings.Contains(base, "notosanssc") && !strings.Contains(base, "sourcehansanssc") {
				return nil
			}
			found = append(found, p)
			return nil
		})
	}
	sort.SliceStable(found, func(i, j int) bool {
		return refFontScore(found[i]) < refFontScore(found[j])
	})
	for _, p := range found {
		add(p)
	}
	return out
}

// refFontScore ranks font files by how close their weight is to Source Han
// Sans Normal (350).
func refFontScore(path string) int {
	b := strings.ToLower(filepath.Base(path))
	switch {
	case strings.Contains(b, "demilight"):
		return 0
	case strings.Contains(b, "light"):
		return 1
	case strings.Contains(b, "normal"):
		return 2
	case strings.Contains(b, "regular"):
		return 3
	case strings.Contains(b, "medium"):
		return 4
	}
	return 5
}

// ----------------------------------------------------------------- matching

// matchGlyphs identifies every rune of the subset font. Unidentified runes are
// counted, they stay obfuscated in the returned text.
func matchGlyphs(sub *sfnt.Font, runes []rune) (map[rune]rune, int, error) {
	db, err := primaryGlyphDB()
	if err != nil {
		return nil, len(runes), err
	}
	mapping := map[rune]rune{}
	var unresolved []rune
	for _, r := range runes {
		if real, ok := db.identify(sub, r); ok {
			mapping[r] = real
		} else {
			unresolved = append(unresolved, r)
		}
	}
	if len(unresolved) == 0 {
		return mapping, 0, nil
	}
	wide, err := extendedGlyphDB()
	if err != nil {
		return mapping, len(unresolved), nil
	}
	var missing []rune
	for _, r := range unresolved {
		if real, ok := wide.identify(sub, r); ok {
			mapping[r] = real
		} else {
			missing = append(missing, r)
		}
	}
	return mapping, len(missing), nil
}

// identify returns the reference character whose glyph is drawn by r.
func (db *glyphDB) identify(sub *sfnt.Font, r rune) (rune, bool) {
	full, ok := glyphMask(sub, r)
	if !ok {
		return 0, false
	}
	thumb := coarseMask(full)

	// Coarse pass: keep the best handful of candidates.
	type cand struct {
		idx int
		d   float64
	}
	top := make([]cand, 0, coarseTop)
	for i := range db.entries {
		d := maskDist(thumb, db.entries[i].coarse)
		if len(top) < coarseTop {
			top = append(top, cand{i, d})
			if len(top) == coarseTop {
				sort.Slice(top, func(a, b int) bool { return top[a].d < top[b].d })
			}
			continue
		}
		if d >= top[len(top)-1].d {
			continue
		}
		top[len(top)-1] = cand{i, d}
		for j := len(top) - 1; j > 0 && top[j].d < top[j-1].d; j-- {
			top[j], top[j-1] = top[j-1], top[j]
		}
	}

	// Fine pass: full resolution comparison, best distance per character.
	scores := make(map[rune]float64, len(top))
	for _, c := range top {
		e := &db.entries[c.idx]
		ref, ok := glyphMask(db.fonts[e.font], e.r)
		if !ok {
			continue
		}
		d := maskDist(full, ref)
		if prev, ok := scores[e.r]; !ok || d < prev {
			scores[e.r] = d
		}
	}
	best, second := math.Inf(1), math.Inf(1)
	var bestRune rune
	for r, d := range scores {
		if d < best {
			second, best, bestRune = best, d, r
		} else if d < second {
			second = d
		}
	}
	if math.IsInf(best, 1) || best > matchMaxDist {
		return 0, false
	}
	if !math.IsInf(second, 1) && best > matchMargin*second {
		return 0, false // ambiguous
	}
	return bestRune, true
}

// --------------------------------------------------------------- page texts

// translateWorkFont replaces obfuscated characters with the real ones.
func translateWorkFont(mapping map[rune]rune, s string) string {
	if s == "" || len(mapping) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if real, ok := mapping[r]; ok {
			b.WriteRune(real)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// deobfuscateWork rewrites every question text in place. It reports whether a
// subset font was present and whether some glyphs could not be decoded.
func (c *Client) deobfuscateWork(page *WorkPage) (decoded bool, missing int) {
	if page.FontURL == "" {
		return false, 0
	}
	dec, err := c.decodeWorkFont(page.FontURL)
	if err != nil {
		page.FontError = err.Error()
		return false, 0
	}
	tr := func(s string) string { return translateWorkFont(dec.mapping, s) }
	page.Title = tr(page.Title)
	page.Status = tr(page.Status)
	for i := range page.Questions {
		q := &page.Questions[i]
		q.Title = tr(q.Title)
		q.TypeName = tr(q.TypeName)
		q.CorrectAnswer = tr(q.CorrectAnswer)
		for j := range q.Options {
			q.Options[j].Text = tr(q.Options[j].Text)
			q.Options[j].Label = tr(q.Options[j].Label)
		}
		q.Obfuscated = false
	}
	page.NeedsFont = false
	page.FontURL = ""
	return true, dec.missing
}

// ---------------------------------------------------------------- WOFF/WOFF2

// unwrapWOFF turns a WOFF 1.0 container back into a plain sfnt font. Chaoxing
// currently embeds raw TTF data, but older pages reference .woff files.
func unwrapWOFF(data []byte) ([]byte, error) {
	if len(data) < 44 || string(data[:4]) != "wOFF" {
		return data, nil
	}
	flavor := binary.BigEndian.Uint32(data[4:])
	numTables := int(binary.BigEndian.Uint16(data[12:]))
	if numTables <= 0 || len(data) < 44+numTables*20 {
		return nil, errors.New("WOFF 表目录无效")
	}
	type table struct {
		tag                     string
		offset, comp, orig, sum uint32
		body                    []byte
	}
	tables := make([]table, 0, numTables)
	for i := 0; i < numTables; i++ {
		rec := data[44+i*20:]
		t := table{
			tag:    string(rec[0:4]),
			offset: binary.BigEndian.Uint32(rec[4:]),
			comp:   binary.BigEndian.Uint32(rec[8:]),
			orig:   binary.BigEndian.Uint32(rec[12:]),
			sum:    binary.BigEndian.Uint32(rec[16:]),
		}
		end := uint64(t.offset) + uint64(t.comp)
		if end > uint64(len(data)) {
			return nil, errors.New("WOFF 表越界")
		}
		body := data[t.offset:end]
		if t.comp < t.orig {
			zr, err := zlib.NewReader(bytes.NewReader(body))
			if err != nil {
				return nil, fmt.Errorf("WOFF 表 %s 解压失败: %w", t.tag, err)
			}
			dec, err := readAllLimited(zr, int64(t.orig))
			zr.Close()
			if err != nil {
				return nil, fmt.Errorf("WOFF 表 %s 解压失败: %w", t.tag, err)
			}
			body = dec
		}
		if uint32(len(body)) != t.orig {
			return nil, fmt.Errorf("WOFF 表 %s 长度不符", t.tag)
		}
		t.body = body
		tables = append(tables, t)
	}
	sort.Slice(tables, func(i, j int) bool { return tables[i].tag < tables[j].tag })

	entrySelector := 0
	for 1<<(entrySelector+1) <= numTables {
		entrySelector++
	}
	searchRange := (1 << entrySelector) * 16
	rangeShift := numTables*16 - searchRange

	out := make([]byte, 12, 12+numTables*16)
	binary.BigEndian.PutUint32(out[0:], flavor)
	binary.BigEndian.PutUint16(out[4:], uint16(numTables))
	binary.BigEndian.PutUint16(out[6:], uint16(searchRange))
	binary.BigEndian.PutUint16(out[8:], uint16(entrySelector))
	binary.BigEndian.PutUint16(out[10:], uint16(rangeShift))

	offset := 12 + numTables*16
	for _, t := range tables {
		dir := make([]byte, 16)
		copy(dir[0:4], t.tag)
		binary.BigEndian.PutUint32(dir[4:], t.sum)
		binary.BigEndian.PutUint32(dir[8:], uint32(offset))
		binary.BigEndian.PutUint32(dir[12:], t.orig)
		out = append(out, dir...)
		offset += (len(t.body) + 3) &^ 3
	}
	for _, t := range tables {
		out = append(out, t.body...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	return out, nil
}

func readAllLimited(r io.Reader, limit int64) ([]byte, error) {
	buf := bytes.NewBuffer(make([]byte, 0, limit))
	n, err := buf.ReadFrom(r)
	if err != nil {
		return nil, err
	}
	if n != limit {
		return nil, errors.New("长度不符")
	}
	return buf.Bytes(), nil
}
