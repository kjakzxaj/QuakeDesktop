package main

import (
	"embed"
	"io/fs"
	"log"
	"os"

	"quake-desktop/internal/config"
	"quake-desktop/internal/quakeapi"
	"quake-desktop/internal/server"
)

//go:embed web/*
var embeddedUI embed.FS

func main() {
	if err := run(); err != nil {
		fatalError("Quake 桌面端无法启动", err.Error())
		os.Exit(1)
	}
}

func run() error {
	store, err := config.New()
	if err != nil {
		return err
	}
	ui, err := fs.Sub(embeddedUI, "web")
	if err != nil {
		return err
	}
	srv, err := server.New(store, quakeapi.New(""), ui)
	if err != nil {
		return err
	}
	defer srv.Close()

	url, err := srv.Listen()
	if err != nil {
		return err
	}
	return openUI(url)
}

func init() {
	log.SetFlags(0)
	// Never print secrets; keep default logger quiet for production GUI.
	log.SetOutput(os.Stderr)
}
