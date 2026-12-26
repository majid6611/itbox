package app

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestOrder(t *testing.T) {
	p := func(n int64) *int64 { return &n }
	for _, c := range []struct {
		ids    []int64
		moving int64
		before *int64
		want   string
	}{
		{[]int64{1, 2, 3}, 3, p(1), "[3 1 2]"},
		{[]int64{1, 2, 3}, 1, nil, "[2 3 1]"},
		{[]int64{1, 2}, 9, p(2), "[1 9 2]"},
		{[]int64{1, 2}, 9, p(77), "[1 2 9]"},
		{[]int64{1, 2, 3}, 2, p(2), "[1 3 2]"},
		{nil, 9, nil, "[9]"},
	} {
		if got := fmt.Sprint(order(c.ids, c.moving, c.before)); got != c.want {
			t.Errorf("%v %d: got %s want %s", c.ids, c.moving, got, c.want)
		}
	}
}

func (f *fixture) card(user string, board, col int64, title string) int64 {
	f.t.Helper()
	return id(f.must(user, "POST", fmt.Sprintf("%s/boards/%d/cards", base, board), fmt.Sprintf(`{"column_id":%d,"title":%q}`, col, title)))
}

// shape is the board as "column:card,card|column:...".
func (f *fixture) shape(user string, board int64) string {
	f.t.Helper()
	var cols []string
	for _, c := range f.columns(user, board) {
		var titles []string
		for _, card := range c["cards"].([]any) {
			titles = append(titles, card.(map[string]any)["title"].(string))
		}
		cols = append(cols, c["name"].(string)+":"+strings.Join(titles, ","))
	}
	return strings.Join(cols, "|")
}

// setup is a board with ann (admin) and ben, and its three column ids.
func setup(t *testing.T) (*fixture, int64, []int64) {
	f := newFixture(t)
	b := f.board("ann", "ben")
	var cols []int64
	for _, c := range f.columns("ann", b) {
		cols = append(cols, id(c))
	}
	return f, b, cols
}

func cardURL(n int64) string { return fmt.Sprintf("%s/cards/%d", base, n) }
func onBoard(n int64) string { return fmt.Sprintf("%s/boards/%d", base, n) }

func TestMoveWithinAndBetweenColumnsPersists(t *testing.T) {
	f, b, cols := setup(t)
	a := f.card("ben", b, cols[0], "a")
	f.card("ben", b, cols[0], "b")
	c := f.card("ben", b, cols[0], "c")
	f.must("ben", "POST", cardURL(c)+"/move", fmt.Sprintf(`{"column_id":%d,"before":%d}`, cols[0], a))
	if got := f.shape("ann", b); got != "To do:c,a,b|Doing:|Done:" {
		t.Fatal(got)
	}
	f.must("ben", "POST", cardURL(a)+"/move", fmt.Sprintf(`{"column_id":%d,"before":null}`, cols[1]))
	if got := f.shape("ann", b); got != "To do:c,b|Doing:a|Done:" {
		t.Fatal(got)
	}
}

// positions fails unless every column is numbered 0..n-1.
func (f *fixture) positions(board int64) {
	f.t.Helper()
	var bad int
	err := f.a.DB.QueryRow(f.t.Context(), `SELECT count(*) FROM (
		SELECT position, row_number() OVER (PARTITION BY column_id ORDER BY position, id) - 1 AS want
		FROM task_cards WHERE board_id = $1 AND archived_at IS NULL) x WHERE position <> want`, board).Scan(&bad)
	if err != nil || bad != 0 {
		f.t.Fatalf("%d cards out of place %v", bad, err)
	}
}

func TestConcurrentMovesKeepEveryCard(t *testing.T) {
	f, b, cols := setup(t)
	var ids []int64
	for i := range 20 {
		ids = append(ids, f.card("ann", b, cols[0], fmt.Sprint(i)))
	}
	var wg sync.WaitGroup
	for i, n := range ids {
		wg.Go(func() {
			code, out := f.call([]string{"ann", "ben"}[i%2], "POST", cardURL(n)+"/move", fmt.Sprintf(`{"column_id":%d,"before":%d}`, cols[i%2], ids[(i+3)%20]))
			if code != 204 {
				t.Error(code, out)
			}
		})
	}
	wg.Wait()
	total := 0
	for _, c := range f.columns("ann", b) {
		total += len(c["cards"].([]any))
	}
	if total != 20 {
		t.Fatal(total)
	}
	f.positions(b)
}

func TestColumnsAreAdminOnlyAndKeepTheirOrder(t *testing.T) {
	f, b, cols := setup(t)
	p := onBoard(b) + "/columns"
	f.want(403, "ben", "POST", p, `{"name":"Later"}`)
	f.want(403, "ben", "PATCH", fmt.Sprintf("%s/%d", p, cols[0]), `{"name":"x"}`)
	f.want(403, "ben", "POST", fmt.Sprintf("%s/%d/move", p, cols[2]), fmt.Sprintf(`{"before":%d}`, cols[0]))
	f.want(403, "ben", "DELETE", fmt.Sprintf("%s/%d", p, cols[0]), "")
	f.must("ann", "POST", p, `{"name":"Later"}`)
	f.must("ann", "PATCH", fmt.Sprintf("%s/%d", p, cols[0]), `{"name":"Next"}`)
	f.must("ann", "POST", fmt.Sprintf("%s/%d/move", p, cols[2]), fmt.Sprintf(`{"before":%d}`, cols[0]))
	if got := f.shape("ben", b); got != "Done:|Next:|Doing:|Later:" {
		t.Fatal(got)
	}
}

func TestRemovingColumnNeedsATargetForItsCards(t *testing.T) {
	f, b, cols := setup(t)
	f.card("ann", b, cols[0], "live")
	gone := f.card("ann", b, cols[0], "old")
	f.card("ann", b, cols[1], "there")
	if _, err := f.a.DB.Exec(t.Context(), `UPDATE task_cards SET archived_at = now() WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	p := fmt.Sprintf("%s/columns/%d", onBoard(b), cols[0])
	f.want(409, "ann", "DELETE", p, "")
	f.want(409, "ann", "DELETE", p+fmt.Sprintf("?to=%d", cols[0]), "")
	f.must("ann", "DELETE", p+fmt.Sprintf("?to=%d", cols[1]), "")
	if got := f.shape("ann", b); got != "Doing:there,live|Done:" {
		t.Fatal(got)
	}
	var col int64
	f.a.DB.QueryRow(t.Context(), `SELECT column_id FROM task_cards WHERE id = $1`, gone).Scan(&col)
	if col != cols[1] {
		t.Fatal("archived card left behind")
	}
	f.positions(b)
}

func TestLastColumnStays(t *testing.T) {
	f, b, cols := setup(t)
	for _, c := range cols[:2] {
		f.must("ann", "DELETE", fmt.Sprintf("%s/columns/%d", onBoard(b), c), "")
	}
	f.want(409, "ann", "DELETE", fmt.Sprintf("%s/columns/%d", onBoard(b), cols[2]), "")
}

func TestStaleSaveIsRefused(t *testing.T) {
	f, b, cols := setup(t)
	n := f.card("ann", b, cols[0], "a")
	f.must("ann", "PATCH", cardURL(n), `{"rev":1,"title":"a","description":"first","assignee":"ben","due":"2027-01-03"}`)
	out := f.want(409, "ben", "PATCH", cardURL(n), `{"rev":1,"title":"a","description":"second","assignee":null,"due":null}`)
	now := out["card"].(map[string]any)
	if now["description"] != "first" || now["rev"] != float64(2) || now["assignee"] != "ben" || now["due"] != "2027-01-03" {
		t.Fatal(now)
	}
	got := f.must("ben", "GET", cardURL(n), "")
	if got["description"] != "first" || got["column_id"] != float64(cols[0]) {
		t.Fatal(got)
	}
}

func TestCardRules(t *testing.T) {
	f, b, cols := setup(t)
	p := onBoard(b) + "/cards"
	f.want(400, "ann", "POST", p, fmt.Sprintf(`{"column_id":%d,"title":" "}`, cols[0]))
	f.want(400, "ann", "POST", p, fmt.Sprintf(`{"column_id":%d,"title":"%s"}`, cols[0], strings.Repeat("é", 201)))
	n := f.card("ann", b, cols[0], strings.Repeat("é", 200))
	f.want(400, "ann", "PATCH", cardURL(n), `{"rev":1,"title":"a","description":"`+strings.Repeat("x", 5001)+`"}`)
	f.want(400, "ann", "PATCH", cardURL(n), `{"rev":1,"title":"a","assignee":"cat"}`)
	f.want(400, "ann", "PATCH", cardURL(n), `{"rev":1,"title":"a","due":"tomorrow"}`)
}

func TestSomethingThatJustWentAway(t *testing.T) {
	f, b, cols := setup(t)
	n := f.card("ann", b, cols[1], "a")
	f.must("ann", "DELETE", fmt.Sprintf("%s/columns/%d", onBoard(b), cols[0]), "")
	f.want(409, "ben", "POST", cardURL(n)+"/move", fmt.Sprintf(`{"column_id":%d}`, cols[0]))
	f.want(409, "ben", "POST", onBoard(b)+"/cards", fmt.Sprintf(`{"column_id":%d,"title":"b"}`, cols[0]))
	f.want(404, "ben", "POST", cardURL(999999)+"/move", fmt.Sprintf(`{"column_id":%d}`, cols[1]))
}

func TestAnotherBoardsThingsAreOutOfReach(t *testing.T) {
	f, b, cols := setup(t)
	n := f.card("ann", b, cols[0], "secret")
	other := f.board("cat")
	theirs := id(f.columns("cat", other)[0])
	f.want(404, "cat", "GET", cardURL(n), "")
	f.want(404, "cat", "PATCH", cardURL(n), `{"rev":1,"title":"x"}`)
	f.want(404, "cat", "POST", cardURL(n)+"/move", fmt.Sprintf(`{"column_id":%d}`, theirs))
	f.want(409, "ann", "POST", cardURL(n)+"/move", fmt.Sprintf(`{"column_id":%d}`, theirs))
	f.want(409, "cat", "POST", onBoard(other)+"/cards", fmt.Sprintf(`{"column_id":%d,"title":"b"}`, cols[0]))
	f.want(404, "cat", "DELETE", fmt.Sprintf("%s/columns/%d", onBoard(other), cols[0]), "")
}

func TestUnchangedBoardSendsNothing(t *testing.T) {
	f, b, cols := setup(t)
	v := int(f.must("ann", "GET", onBoard(b), "")["version"].(float64))
	since := fmt.Sprintf("%s?since=%d", onBoard(b), v)
	if code, raw := f.raw("ben", "GET", since, ""); code != 204 || len(raw) != 0 {
		t.Fatal(code, string(raw))
	}
	f.card("ann", b, cols[0], "a")
	if got := f.must("ben", "GET", since, ""); !slices.Contains([]any{float64(v + 1)}, got["version"]) {
		t.Fatal(got["version"])
	}
}

// A form on another page of the same site can post text, but not JSON.
func TestOnlyJSONIsAccepted(t *testing.T) {
	f := newFixture(t)
	req, _ := http.NewRequest("POST", f.api.URL+base+"/boards", strings.NewReader(`{"name":"forged"}`))
	req.Header.Set("Cookie", "itp_employee_session=ann")
	req.Header.Set("Content-Type", "text/plain")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatal(res.StatusCode)
	}
}
