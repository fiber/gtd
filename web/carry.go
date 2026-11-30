package web

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/fiber/gtd/core"
)

// Carrying an area to another server (store/carry.go), in three steps the
// user takes in their browser: download it here, bring it in there, and,
// with the receipt shown there, remove it here.

const maxCarry = 2 << 30 // an area with its files, as one upload

// carriedOut is what the user downloaded and has not removed yet, by area.
type carriedOut struct {
	Space   string    `json:"space"`
	Title   string    `json:"title"`
	Receipt string    `json:"receipt"`
	IDs     []string  `json:"ids"`
	At      time.Time `json:"at"`
}

func (s *Server) carriedState(user string) map[string]carriedOut {
	m := map[string]carriedOut{}
	s.st.GetUserState(user, "carried", &m)
	return m
}

// carryOut sends an area with everything under it as one file.
//
//	GET /items/{id}/carry → the bundle (application/zip)
func (s *Server) carryOut(w http.ResponseWriter, r *http.Request, a actor) error {
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	it, err := v.Find(r.PathValue("id"))
	if err != nil {
		return err
	}
	// Into a file first: a download that breaks off halfway must not look
	// like a whole one.
	tmp, err := os.CreateTemp("", "gtd-carry-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	rep, err := v.ExportArea(it.ID, tmp)
	if err != nil {
		return err
	}
	s.linkMu.Lock()
	m := s.carriedState(a.user)
	m[it.ID] = carriedOut{Space: it.Space, Title: rep.Title, Receipt: rep.Receipt, IDs: rep.IDs, At: s.st.Now()}
	err = s.st.PutUserState(a.user, "carried", m)
	s.linkMu.Unlock()
	if err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '-'
	}, rep.Title)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="gtd-area-`+name+`.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	_, err = io.Copy(w, tmp)
	return err
}

// carryIn brings an area in from a file another gtd server made.
//
//	POST /carry (multipart, part "file") → store.Carried, with the receipt
func (s *Server) carryIn(w http.ResponseWriter, r *http.Request, a actor) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxCarry)
	mr, err := r.MultipartReader()
	if err != nil {
		return fmt.Errorf("%w: %v", core.ErrInvalid, err)
	}
	for {
		p, err := mr.NextPart()
		if err != nil {
			return fmt.Errorf("%w: no file part", core.ErrInvalid)
		}
		if p.FormName() != "file" {
			continue
		}
		tmp, err := os.CreateTemp("", "gtd-carry-*.zip")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()
		size, err := io.Copy(tmp, p)
		if err != nil {
			return fmt.Errorf("%w: the file did not arrive whole (%v)", core.ErrInvalid, err)
		}
		zr, err := zip.NewReader(tmp, size)
		if err != nil {
			return fmt.Errorf("%w: this is not an area carried from a gtd server (%v)", core.ErrInvalid, err)
		}
		v, err := s.st.View(a.user)
		if err != nil {
			return err
		}
		rep, err := v.ImportArea(zr)
		if err != nil {
			return err
		}
		return reply(w, rep)
	}
}

// carriedAway removes, here, an area that was brought in on another server.
// The receipt that server showed proves it read the very file this one
// made: without it nothing is removed.
//
//	POST /items/{id}/carried {receipt, to} → {removed}
func (s *Server) carriedAway(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Receipt string `json:"receipt"`
		To      string `json:"to"`
	}
	if err := body(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	out, ok := s.carriedState(a.user)[id]
	if !ok {
		return &keyError{http.StatusConflict, "err.carry_not_downloaded", ""}
	}
	if strings.ToLower(strings.TrimSpace(in.Receipt)) != out.Receipt {
		return &keyError{http.StatusBadRequest, "err.carry_wrong_receipt", "receipt"}
	}
	to := strings.Join(strings.Fields(in.To), " ")
	if to == "" || len(to) > 60 {
		to = "another server"
	}
	v, err := s.st.View(a.user)
	if err != nil {
		return err
	}
	n, err := v.RemoveCarried(out.Space, out.IDs, to)
	if err != nil {
		return err
	}
	s.linkMu.Lock()
	m := s.carriedState(a.user)
	delete(m, id)
	err = s.st.PutUserState(a.user, "carried", m)
	s.linkMu.Unlock()
	if err != nil {
		return err
	}
	return reply(w, map[string]int{"removed": n})
}
