package web

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/fiber/gtd/core"
)

// TestCarryOverHTTP: an area is downloaded on one server, brought in on
// another, and removed on the first with the receipt the second showed.
// Without that receipt, or with a wrong one, nothing is removed.
func TestCarryOverHTTP(t *testing.T) {
	home, work := newSite(t), newSite(t)
	robin, there := home.login("robin"), work.login("dana")
	gtt := robin.create("robin", map[string]any{"kind": "area", "title": "GTT Work"})
	p := robin.create("robin", map[string]any{"kind": "project", "title": "Exporter rewritten", "area": gtt})
	a := robin.create("robin", map[string]any{"kind": "action", "title": "Sketch the exporter", "project": p, "body": "Two layouts."})
	sha := upload(t, robin, a, "sketch.txt", "boxes and arrows")
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{{"type": "comment", "item": a, "payload": map[string]any{"body": "asked Kim"}}}}, nil)
	own := robin.create("robin", map[string]any{"kind": "action", "title": "Renew the passport"})

	// Removing before anything was downloaded is refused.
	if code, body := robin.do("POST", "/api/v1/items/"+gtt+"/carried", map[string]string{"receipt": "000000000000"}, nil); code != 409 || !strings.Contains(body, "err.carry_not_downloaded") {
		t.Errorf("removing without a download: %d %s", code, body)
	}
	res, file := robin.raw("/api/v1/items/" + gtt + "/carry")
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/zip" || !strings.Contains(res.Header.Get("Content-Disposition"), "gtd-area-GTT-Work.zip") {
		t.Fatalf("the download: %d %v", res.StatusCode, res.Header)
	}
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+gtt, nil, &iv)
	if iv.CarriedAt == nil {
		t.Error("the area's page does not say it was downloaded")
	}
	if res, _ := home.login("jo").raw("/api/v1/items/" + gtt + "/carry"); res.StatusCode != 404 {
		t.Errorf("someone else downloads the area: %d", res.StatusCode)
	}

	// Bringing it in on the other server.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, _ := mw.CreateFormFile("file", "gtd-area.zip")
	part.Write([]byte(file))
	mw.Close()
	req, _ := http.NewRequest("POST", work.url+"/api/v1/carry", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	up, err := there.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(up.Body)
	up.Body.Close()
	if up.StatusCode != 200 {
		t.Fatalf("bringing it in: %d %s", up.StatusCode, data)
	}
	receipt := string(data[bytes.Index(data, []byte(`"receipt":"`))+11:])
	receipt = receipt[:strings.Index(receipt, `"`)]
	if len(receipt) != 12 {
		t.Fatalf("the receipt: %q in %s", receipt, data)
	}
	iv = ItemView{}
	there.ok("GET", "/api/v1/items/"+a, nil, &iv)
	if iv.Space != "dana" || iv.Owner != "dana" || iv.Project != p || iv.Body != "Two layouts." || len(iv.Attachments) != 1 || iv.State != core.StNext || iv.WaitingOn != "" {
		t.Errorf("the action on the other server: %+v", iv.Item)
	}
	if got, _ := there.raw("/api/v1/att/" + sha); got.StatusCode != 200 {
		t.Errorf("its file there: %d", got.StatusCode)
	}

	// Removing it where it was needs that receipt.
	if code, body := robin.do("POST", "/api/v1/items/"+gtt+"/carried", map[string]string{"receipt": "000000000000"}, nil); code != 400 || !strings.Contains(body, "err.carry_wrong_receipt") {
		t.Errorf("a wrong receipt: %d %s", code, body)
	}
	var gone struct{ Removed int }
	robin.ok("POST", "/api/v1/items/"+gtt+"/carried", map[string]string{"receipt": strings.ToUpper(receipt), "to": "work"}, &gone)
	if gone.Removed != 3 {
		t.Errorf("removed %d, want 3", gone.Removed)
	}
	for _, id := range []string{gtt, p, a} {
		if code, _ := robin.do("GET", "/api/v1/items/"+id, nil, nil); code != 404 {
			t.Errorf("%s is still on the first server: %d", id, code)
		}
	}
	if code, _ := robin.do("GET", "/api/v1/items/"+own, nil, nil); code != 200 {
		t.Errorf("what was not in the area is gone: %d", code)
	}
}
