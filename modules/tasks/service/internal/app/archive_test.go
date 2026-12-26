package app

import (
	"fmt"
	"strings"
	"testing"
)

func TestMemberArchivesAndRestoresAtTheBottom(t *testing.T) {
	f, b, cols := setup(t)
	a := f.card("ann", b, cols[0], "a")
	f.card("ann", b, cols[0], "b")
	f.must("ben", "POST", cardURL(a)+"/archive", "")
	if got := f.shape("ann", b); got != "To do:b|Doing:|Done:" {
		t.Fatal(got)
	}
	f.positions(b)
	list := f.must("ben", "GET", onBoard(b)+"/archived", "")["list"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["title"] != "a" || list[0].(map[string]any)["column"] != "To do" {
		t.Fatal(list)
	}
	f.want(409, "ben", "PATCH", cardURL(a), `{"rev":1,"title":"x"}`)
	f.want(409, "ben", "POST", cardURL(a)+"/move", fmt.Sprintf(`{"column_id":%d}`, cols[1]))
	f.must("ben", "POST", cardURL(a)+"/restore", "")
	if got := f.shape("ann", b); got != "To do:b,a|Doing:|Done:" {
		t.Fatal(got)
	}
	f.positions(b)
}

func TestOnlyBoardAdminDeletesAndOnlyArchived(t *testing.T) {
	f, b, cols := setup(t)
	n := f.card("ben", b, cols[0], "a")
	f.want(409, "ann", "DELETE", cardURL(n), "")
	f.must("ben", "POST", cardURL(n)+"/archive", "")
	f.want(403, "ben", "DELETE", cardURL(n), "")
	f.want(404, "cat", "DELETE", cardURL(n), "")
	f.must("ann", "DELETE", cardURL(n), "")
	f.want(404, "ann", "GET", cardURL(n), "")
}

func TestAdminListHasNoCardText(t *testing.T) {
	f, b, cols := setup(t)
	f.card("ann", b, cols[0], "very private")
	_, raw := f.raw(boss, "GET", "/api/tasks/boards", "")
	if strings.Contains(string(raw), "private") {
		t.Fatal(string(raw))
	}
	got := f.must(boss, "GET", "/api/tasks/boards", "")["list"].([]any)[0].(map[string]any)
	if got["name"] != "Office move" || got["members"] != float64(2) || got["cards"] != float64(1) || fmt.Sprint(got["admins"]) != "[ann]" {
		t.Fatal(got)
	}
	f.want(404, "cat", "GET", cardURL(1), "")
}

func TestAdminCanRescueOrDeleteABoard(t *testing.T) {
	f, b, cols := setup(t)
	f.card("ann", b, cols[0], "a")
	p := fmt.Sprintf("/api/tasks/boards/%d", b)
	f.want(400, boss, "PUT", p+"/admins/zed", "")
	f.must(boss, "PUT", p+"/admins/cat", "")
	if f.must("cat", "GET", onBoard(b), "")["admin"] != true {
		t.Fatal("not admin")
	}
	f.must(boss, "DELETE", p, "")
	f.want(404, "ann", "GET", onBoard(b), "")
	f.want(404, boss, "DELETE", p, "")
	if people := f.must(boss, "GET", "/api/tasks/people", "")["list"].([]any); len(people) != 4 {
		t.Fatal(people)
	}
}

func TestEmployeeCookieCannotUseAdminRoutes(t *testing.T) {
	f, b, _ := setup(t)
	f.want(401, "ann", "GET", "/api/tasks/boards", "")
	f.want(401, "ann", "DELETE", fmt.Sprintf("/api/tasks/boards/%d", b), "")
	f.want(401, boss, "GET", onBoard(b), "")
}
