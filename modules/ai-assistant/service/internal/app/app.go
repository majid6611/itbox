// Package app is the AI assistant: it holds the chosen model, answers
// questions from the wiki and writes draft summaries of meeting transcripts.
//
// It never reads wiki pages or transcripts from the database. It asks those
// modules with the person's own session cookie, so who may read what is decided
// where it always was.
package app

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type App struct {
	DB *pgxpool.Pool
	// Base URLs of the model engine, the platform, and the modules it reads.
	Engine, Platform, Wiki, Transcripts, Mail string
	Hardware                                  func() Hardware

	turn chan struct{} // held while the model is working
	wake chan struct{} // the chosen model changed

	mu       sync.Mutex
	progress int             // download, 0 to 100
	failed   bool            // the last download failed
	asking   map[string]bool // who has a question waiting
}

// New makes an App; the caller fills in the addresses.
func New(db *pgxpool.Pool) *App {
	return &App{
		DB: db, Hardware: ReadHardware,
		turn: make(chan struct{}, 1), wake: make(chan struct{}, 1),
		asking: map[string]bool{},
	}
}

func (a *App) chosen(ctx context.Context) (Model, bool, error) {
	var id string
	if err := a.DB.QueryRow(ctx, `SELECT model FROM ai_settings`).Scan(&id); err != nil {
		return Model{}, false, err
	}
	m, ok := modelByID(id)
	return m, ok, nil
}

// ready is the model to use, if one is chosen and downloaded.
func (a *App) ready(ctx context.Context) (Model, bool, error) {
	m, ok, err := a.chosen(ctx)
	if err != nil || !ok {
		return m, false, err
	}
	have, err := a.downloaded(ctx)
	if err != nil {
		return m, false, err
	}
	return m, have[m.Tag], nil
}

func (a *App) download(ctx context.Context) {
	m, ok, err := a.chosen(ctx)
	if err != nil || !ok {
		return
	}
	have, err := a.downloaded(ctx)
	if err != nil || have[m.Tag] {
		return
	}
	a.setDownload(0, false)
	// A different choice stops this download.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
				if now, _, err := a.chosen(ctx); err == nil && now.ID != m.ID {
					cancel()
				}
			}
		}
	}()
	if err := a.pull(ctx, m.Tag, func(p int) { a.setDownload(p, false) }); err != nil {
		if ctx.Err() == nil {
			log.Printf("download %s: %v", m.Tag, err)
			a.setDownload(0, true)
		}
		return
	}
	a.setDownload(100, false)
}

func (a *App) setDownload(progress int, failed bool) {
	a.mu.Lock()
	a.progress, a.failed = progress, failed
	a.mu.Unlock()
}

// Download keeps the chosen model present, until ctx ends. A download cut off
// by a restart or a lost connection carries on from here.
func (a *App) Download(ctx context.Context) {
	for ctx.Err() == nil {
		a.download(ctx)
		select {
		case <-ctx.Done():
		case <-a.wake:
		case <-time.After(30 * time.Second):
		}
	}
}
