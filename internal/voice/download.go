package voice

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
)

// ErrDownloading is returned while another download runs.
var ErrDownloading = errors.New("já há um download em andamento")

// partExt marks a download not yet checked.
const partExt = ".parte"

// Download fetches a model of the catalog, checks its SHA1 and chooses it.
// progress (may be nil) gets the bytes read and the total. On any failure
// nothing new is left and a model already there is kept.
func (s *Service) Download(ctx context.Context, id string, progress func(done, total int64)) error {
	m, ok := s.model(id)
	if !ok {
		return errors.New("modelo desconhecido")
	}
	s.run.Lock()
	busy := s.downloading
	s.downloading = true
	s.run.Unlock()
	if busy {
		return ErrDownloading
	}
	defer func() {
		s.run.Lock()
		s.downloading = false
		s.run.Unlock()
	}()
	ctx, done, err := s.job(ctx)
	if err != nil {
		return err
	}
	defer done()
	if err := s.fetch(ctx, m, progress); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("baixando %s: %w", m.ID, err)
	}
	return s.Use(m.ID)
}

func (s *Service) fetch(ctx context.Context, m Model, progress func(done, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.c.BaseURL+"/"+m.File, nil)
	if err != nil {
		return err
	}
	res, err := s.c.Client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("o servidor respondeu %s", res.Status)
	}
	total := res.ContentLength
	if total <= 0 {
		total = m.Size
	}
	if err := os.MkdirAll(s.c.ModelsDir, 0o755); err != nil {
		return err
	}
	part := s.path(m) + partExt
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer os.Remove(part) // gone after the rename below
	defer f.Close()
	hash := sha1.New()
	count := &counter{total: total, report: progress}
	if _, err := io.Copy(io.MultiWriter(f, hash, count), res.Body); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != m.SHA1 {
		return errors.New("o arquivo não confere com o publicado; tente de novo")
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(part, s.path(m))
}

// counter reports the bytes written to it.
type counter struct {
	done, total int64
	report      func(done, total int64)
}

func (c *counter) Write(p []byte) (int, error) {
	c.done += int64(len(p))
	if c.report != nil {
		c.report(c.done, c.total)
	}
	return len(p), nil
}
