package app

import (
	"archive/zip"
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func docx(paragraphs ...string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, _ := z.Create("word/document.xml")
	f.Write([]byte(`<w:document xmlns:w="x"><w:body>`))
	for _, p := range paragraphs {
		f.Write([]byte(`<w:p><w:r><w:t>` + p + `</w:t></w:r></w:p>`))
	}
	f.Write([]byte(`</w:body></w:document>`))
	z.Close()
	return b.Bytes()
}

func TestWordFileKeepsHeadingsWithTheirClause(t *testing.T) {
	got, err := extract(t.Context(), "a.DOCX", docx("7. Termination", "Either party may end this agreement with 90 days notice.", "Signed."))
	if err != nil {
		t.Fatal(err)
	}
	want := []block{{0, "7. Termination Either party may end this agreement with 90 days notice."}, {0, "Signed."}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestPDFTextCarriesThePageNumber(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext not installed")
	}
	pdf := `%PDF-1.4
1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj
2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj
3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 300 300]/Resources<</Font<</F 5 0 R>>>>/Contents 4 0 R>>endobj
4 0 obj<</Length 60>>stream
BT /F 12 Tf 20 200 Td (The fee is 500 per month.) Tj ET
endstream endobj
5 0 obj<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>endobj
trailer<</Root 1 0 R>>
%%EOF`
	got, err := extract(t.Context(), "a.pdf", []byte(pdf))
	if err != nil || len(got) != 1 || got[0] != (block{1, "The fee is 500 per month."}) {
		t.Errorf("got %+v %v", got, err)
	}
	if _, err := extract(t.Context(), "a.pdf", []byte("not a pdf")); !errors.Is(err, errUnreadable) {
		t.Errorf("damaged: %v", err)
	}
}

func TestEmptyAndUnknownFiles(t *testing.T) {
	if _, err := extract(t.Context(), "a.docx", docx("")); !errors.Is(err, errNoText) {
		t.Errorf("empty: %v", err)
	}
	if _, err := extract(t.Context(), "a.docx", []byte("junk")); !errors.Is(err, errUnreadable) {
		t.Errorf("junk: %v", err)
	}
	if readable("a.exe") || !readable("B.Pdf") {
		t.Error("kinds of file")
	}
}

func TestPickFindsTheClauseInALongFile(t *testing.T) {
	blocks := []block{{1, "This agreement is between Acme and Maple."}}
	for range 40 {
		blocks = append(blocks, block{1, strings.Repeat("The supplier provides the services described. ", 8)})
	}
	blocks = append(blocks, block{9, "Termination: 90 days notice in writing."})
	got, partial := pick(blocks, "What is the notice period for termination?")
	if !partial || got[0].Page != 9 {
		t.Errorf("the matching clause comes first: %v %+v", partial, got[0])
	}
	// A word that is everywhere must not crowd the opening out.
	if crowded, _ := pick(blocks, "who is the supplier of the services?"); !slices.Contains(crowded, blocks[0]) {
		t.Error("the opening is read even when many paragraphs match")
	}
	if !slices.Contains(got, blocks[0]) {
		t.Error("the start of the file comes along")
	}
	n := 0
	for _, b := range got {
		n += len(b.Text)
	}
	if n > documentBudget {
		t.Errorf("too much for the model: %d", n)
	}
	if short, partial := pick(blocks[:1], "anything"); partial || len(short) != 1 {
		t.Error("a short file goes whole")
	}
}

func TestAskAboutAFileFollowsFileAccess(t *testing.T) {
	f := newFixture(t)
	f.choose()
	// The platform: ann's file can be read by ann only.
	platform := f.a.Platform
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/portal/files/download" {
			res, err := http.DefaultClient.Do(mustRequest(r, platform+r.URL.String()))
			if err == nil {
				w.WriteHeader(res.StatusCode)
			}
			return
		}
		c, _ := r.Cookie(employeeCookie)
		if c == nil || c.Value != "ann" || r.URL.Query().Get("path") != "ann/contract.docx" {
			w.WriteHeader(404)
			return
		}
		w.Write(docx("Either party may end this agreement with 90 days notice."))
	}))
	t.Cleanup(files.Close)
	f.a.Platform = files.URL

	const q = `{"path":"ann/contract.docx","question":"What is the notice period?"}`
	if status, out := f.do("POST", "/api/portal/ai/file-ask", "ben", q); status != 404 || out["detail"] != "no_file" {
		t.Errorf("not ben's file: %d %v", status, out)
	}
	if status, _ := f.do("POST", "/api/portal/ai/file-ask", "cat", q); status != 403 {
		t.Errorf("assistant unticked: %d", status)
	}
	if len(f.sent) != 0 {
		t.Fatalf("nothing should have reached the model: %v", f.sent)
	}
	status, out := f.do("POST", "/api/portal/ai/file-ask", "ann", q)
	if status != 200 || out["answer"] != "Three weeks." || out["partial"] != false || len(out["passages"].([]any)) != 1 {
		t.Fatalf("answer: %d %v", status, out)
	}
	if !strings.Contains(f.sent[0], "90 days") {
		t.Errorf("sent: %s", f.sent[0])
	}
}

func mustRequest(r *http.Request, address string) *http.Request {
	req, _ := http.NewRequestWithContext(r.Context(), r.Method, address, nil)
	req.Header = r.Header
	return req
}
