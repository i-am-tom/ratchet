package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Worker struct {
	Command     []string
	MaxParallel int
}

type Config struct {
	Repo          string
	Owner         string
	Trusted       []string
	Token         string
	Checkout      string
	Worker        Worker
	Listen        string
	Forward       bool
	ForwardUser   string
	WebhookSecret string
}

type file struct {
	Repo        string   `yaml:"repo"`
	Owner       string   `yaml:"owner"`
	Trusted     []string `yaml:"trusted"`
	Checkout    string   `yaml:"checkout"`
	Listen      string   `yaml:"listen"`
	Forward     bool     `yaml:"forward"`
	ForwardUser string   `yaml:"forward_user"`
	Worker      struct {
		Command     []string `yaml:"command"`
		MaxParallel int      `yaml:"max_parallel"`
	} `yaml:"worker"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f file
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	if f.Repo == "" {
		return nil, errors.New("repo: missing")
	}
	if owner, name, ok := strings.Cut(f.Repo, "/"); !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return nil, fmt.Errorf("repo: %q is not owner/name", f.Repo)
	}
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		return nil, errors.New("GITHUB_TOKEN: unset or empty")
	}
	if len(f.Worker.Command) == 0 {
		return nil, errors.New("worker.command: empty")
	}
	secret := os.Getenv("RATCHET_WEBHOOK_SECRET")
	if f.Forward && secret == "" {
		return nil, errors.New("forward: RATCHET_WEBHOOK_SECRET unset or empty")
	}
	if f.Forward && f.ForwardUser == "" {
		return nil, errors.New("forward: forward_user missing")
	}

	c := &Config{
		Repo:          f.Repo,
		Owner:         f.Owner,
		Trusted:       f.Trusted,
		Token:         token,
		Checkout:      f.Checkout,
		Worker:        Worker{Command: f.Worker.Command, MaxParallel: f.Worker.MaxParallel},
		Listen:        f.Listen,
		Forward:       f.Forward,
		ForwardUser:   f.ForwardUser,
		WebhookSecret: secret,
	}
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.Worker.MaxParallel == 0 {
		c.Worker.MaxParallel = 4
	}
	if c.Owner != "" && !slices.Contains(c.Trusted, c.Owner) {
		c.Trusted = append(c.Trusted, c.Owner)
	}
	if c.Checkout == "~" || strings.HasPrefix(c.Checkout, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("checkout: %w", err)
		}
		c.Checkout = filepath.Join(home, c.Checkout[1:])
	}
	return c, nil
}
