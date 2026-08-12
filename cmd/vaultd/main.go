// Command vaultd runs the vault daemon or its doctor subcommand.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"

	"vaultd/internal/app"
	"vaultd/internal/config"
)

func main() {
	fs := flag.NewFlagSet("vaultd", flag.ExitOnError)
	configPath := fs.String("config", defaultConfigPath(), "path to config.toml")
	if len(os.Args) > 1 && os.Args[1] == "doctor" {
		fs.Parse(os.Args[2:])
		cfg, err := config.Load(*configPath)
		if err != nil {
			slog.Error("config", "err", err)
			os.Exit(1)
		}
		if err := app.Doctor(cfg); err != nil {
			slog.Error("doctor", "err", err)
			os.Exit(1)
		}
		return
	}
	fs.Parse(os.Args[1:])
	cfg, err := config.Load(*configPath)
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	if err := app.Run(cfg); err != nil {
		slog.Error("run", "err", err)
		os.Exit(1)
	}
}

func defaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "config.toml"
	}
	return fmt.Sprintf("%s/.config/vaultd/config.toml", home)
}
