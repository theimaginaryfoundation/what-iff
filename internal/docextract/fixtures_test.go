package docextract

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	docxType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	relsHead = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
	relBase  = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	wordNS   = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"`
	sheetNS  = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	slideNS  = `xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
)

// zipOf builds an Office file from name, content pairs.
func zipOf(t testing.TB, parts ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i := 0; i < len(parts); i += 2 {
		f, err := w.Create(parts[i])
		require.NoError(t, err)
		_, err = f.Write([]byte(parts[i+1]))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func rootRels(target string) string {
	return relsHead + `<Relationship Id="rId1" Type="` + relBase + `officeDocument" Target="` + target + `"/></Relationships>`
}

func docxBody(body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><w:document ` + wordNS + `><w:body>` + body + `</w:body></w:document>`
}

func docxOf(t testing.TB, body string, more ...string) []byte {
	return zipOf(t, append([]string{"_rels/.rels", rootRels("word/document.xml"), "word/document.xml", docxBody(body)}, more...)...)
}

// para is a paragraph with properties and plain text.
func para(props, text string) string {
	return `<w:p><w:pPr>` + props + `</w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
}

func sampleDOCX(t testing.TB) []byte {
	item := func(num, level, text string) string {
		return para(`<w:numPr><w:ilvl w:val="`+level+`"/><w:numId w:val="`+num+`"/></w:numPr>`, text)
	}
	body := para(`<w:pStyle w:val="Titel"/>`, "Lease") +
		para(`<w:pStyle w:val="berschrift1"/>`, "Terms") +
		`<w:p><w:pPr><w:tabs><w:tab w:val="left" w:pos="720"/></w:tabs></w:pPr>` +
		`<w:r><w:t xml:space="preserve">The rent is </w:t></w:r><w:r><w:t>900 &amp; due</w:t><w:footnoteReference w:id="2"/></w:r>` +
		`<w:del><w:r><w:delText>gone</w:delText></w:r></w:del><w:r><w:rPr><w:vanish/></w:rPr><w:t>secret</w:t></w:r></w:p>` +
		item("1", "0", "First") + item("1", "1", "Inner") + item("1", "1", "Inner two") + item("1", "0", "Second") +
		item("2", "0", "Bullet") +
		`<w:tbl><w:tr><w:tc>` + para("", "Item") + `</w:tc><w:tc>` + para("", "Cost") + `</w:tc></w:tr>` +
		`<w:tr><w:tc>` + para("", "Heating") + para("", "and water") + `</w:tc><w:tc><w:tbl><w:tr><w:tc>` + para("", "80") + `</w:tc></w:tr></w:tbl>` + para("", "EUR") + `</w:tc></w:tr></w:tbl>` +
		`<w:p><w:r><mc:AlternateContent><mc:Choice><w:txbxContent>` + para("", "In a box") + `</w:txbxContent></mc:Choice>` +
		`<mc:Fallback><w:txbxContent>` + para("", "In a box") + `</w:txbxContent></mc:Fallback></mc:AlternateContent></w:r></w:p>` +
		para("", "End")
	return docxOf(t, body,
		"word/styles.xml", `<w:styles `+wordNS+`><w:style w:type="paragraph" w:styleId="berschrift1"><w:name w:val="heading 1"/></w:style>`+
			`<w:style w:type="paragraph" w:styleId="Titel"><w:name w:val="Title"/></w:style></w:styles>`,
		"word/numbering.xml", `<w:numbering `+wordNS+`><w:abstractNum w:abstractNumId="7">`+
			`<w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1."/></w:lvl>`+
			`<w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="lowerLetter"/><w:lvlText w:val="%1.%2"/></w:lvl></w:abstractNum>`+
			`<w:abstractNum w:abstractNumId="8"><w:lvl w:ilvl="0"><w:numFmt w:val="bullet"/><w:lvlText w:val="*"/></w:lvl></w:abstractNum>`+
			`<w:num w:numId="1"><w:abstractNumId w:val="7"/></w:num><w:num w:numId="2"><w:abstractNumId w:val="8"/></w:num></w:numbering>`,
		"word/footnotes.xml", `<w:footnotes `+wordNS+`><w:footnote w:type="separator" w:id="0">`+para("", "---")+`</w:footnote>`+
			`<w:footnote w:id="2">`+para("", "Before the 5th.")+`</w:footnote></w:footnotes>`,
		"word/comments.xml", `<w:comments `+wordNS+`/>`,
	)
}

func sampleXLSX(t testing.TB) []byte {
	return zipOf(t,
		"_rels/.rels", rootRels("/xl/workbook.xml"),
		"xl/workbook.xml", `<workbook `+sheetNS+`><sheets><sheet name="Budget" sheetId="1" r:id="rId9"/><sheet name="Notes" sheetId="2" state="hidden" r:id="rId8"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels", relsHead+`<Relationship Id="rId8" Type="`+relBase+`worksheet" Target="worksheets/sheet2.xml"/>`+
			`<Relationship Id="rId9" Type="`+relBase+`worksheet" Target="/xl/worksheets/sheet1.xml"/></Relationships>`,
		"xl/styles.xml", `<styleSheet `+sheetNS+`><numFmts><numFmt numFmtId="164" formatCode="[$-409]d\-mmm\-yy;@"/><numFmt numFmtId="165" formatCode="#,##0.00 &quot;days&quot;"/></numFmts>`+
			`<cellStyleXfs><xf numFmtId="14"/></cellStyleXfs><cellXfs><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="164"/><xf numFmtId="165"/><xf numFmtId="22"/></cellXfs></styleSheet>`,
		"xl/sharedStrings.xml", `<sst `+sheetNS+`><si><t>Item</t></si><si><r><t xml:space="preserve">Rent </t></r><r><t>(flat)</t></r><rPh><t>no</t></rPh></si></sst>`,
		"xl/worksheets/sheet1.xml", `<worksheet `+sheetNS+`><sheetData>`+
			`<row r="1"><c r="A1" t="s"><v>0</v></c><c r="C1" t="inlineStr"><is><t>Due	on</t></is></c></row>`+
			`<row r="2"><c r="A2" t="s"><v>1</v></c><c r="B2" s="3"><v>0.30000000000000004</v></c><c r="C2" s="1"><v>46023</v></c><c r="D2" s="2"><v>46024</v></c><c r="E2" s="4"><v>46023.5</v></c></row>`+
			`<row r="4"><c r="A4"><f>SUM(B2:B3)</f><v>7</v></c><c r="B4"><f>NOW()</f></c><c r="C4" t="b"><v>1</v></c><c r="D4" t="e"><v>#DIV/0!</v></c></row>`+
			`<row r="90"><c r="A90"><v>12</v></c><c r="ZZ90"><v>5</v></c></row>`+
			`</sheetData><extLst><ext><t>no</t></ext></extLst></worksheet>`,
		"xl/worksheets/sheet2.xml", `<worksheet `+sheetNS+`><sheetData><row><c t="str"><v>first</v></c><c><v>2</v></c></row></sheetData></worksheet>`,
	)
}

func samplePPTX(t testing.TB) []byte {
	shape := func(ph string, paragraphs ...string) string {
		return `<p:sp><p:nvSpPr><p:nvPr>` + ph + `</p:nvPr></p:nvSpPr><p:txBody>` + strings.Join(paragraphs, "") + `</p:txBody></p:sp>`
	}
	p := func(props, text string) string {
		return `<a:p>` + props + `<a:r><a:t>` + text + `</a:t></a:r></a:p>`
	}
	return zipOf(t,
		"_rels/.rels", rootRels("ppt/presentation.xml"),
		"ppt/presentation.xml", `<p:presentation `+slideNS+`><p:sldIdLst><p:sldId id="256" r:id="rId3"/><p:sldId id="257" r:id="rId2"/></p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels", relsHead+`<Relationship Id="rId2" Type="`+relBase+`slide" Target="slides/slide1.xml"/><Relationship Id="rId3" Type="`+relBase+`slide" Target="slides/slide2.xml"/></Relationships>`,
		"ppt/slides/slide1.xml", `<p:sld show="0" `+slideNS+`>`+shape(``, p("", "Last words"))+`</p:sld>`,
		"ppt/slides/slide2.xml", `<p:sld `+slideNS+`>`+shape(``, p("", "Growth"), p(`<a:pPr lvl="1"/>`, "Up 4%"))+
			shape(`<p:ph type="title"/>`, p("", "Results"))+shape(`<p:ph type="sldNum"/>`, p("", "1"))+
			`<p:graphicFrame><a:tbl><a:tr><a:tc><a:txBody>`+p("", "Q1")+`</a:txBody></a:tc><a:tc><a:txBody>`+p("", "10")+`</a:txBody></a:tc></a:tr></a:tbl></p:graphicFrame></p:sld>`,
		"ppt/slides/_rels/slide2.xml.rels", relsHead+`<Relationship Id="rId1" Type="`+relBase+`notesSlide" Target="../notesSlides/notesSlide1.xml"/></Relationships>`,
		"ppt/notesSlides/notesSlide1.xml", `<p:notes `+slideNS+`>`+shape(`<p:ph type="sldImg"/>`)+shape(`<p:ph type="body" idx="1"/>`, p("", "Thank the team"))+shape(`<p:ph type="sldNum"/>`, p("", "1"))+`</p:notes>`,
	)
}

const sampleIPYNB = `{"nbformat":4,"metadata":{"language_info":{"name":"python"}},"cells":[
{"cell_type":"markdown","source":["# Plan\n","Read the data"]},
{"cell_type":"code","source":"print(1)","outputs":[
 {"output_type":"stream","name":"stdout","text":["1\n"]},
 {"output_type":"display_data","data":{"image/png":"iVBORw0KGgo="}},
 {"output_type":"execute_result","data":{"text/html":"<b>x</b>","text/plain":["x\u0000y"]}},
 {"output_type":"error","ename":"ValueError","evalue":"bad","traceback":["\u001b[0;31mValueError\u001b[0m: bad"]}]},
{"cell_type":"code","source":null,"outputs":[]}]}`
