package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/i-am-tom/ratchet/internal/decide"
	"go.yaml.in/yaml/v3"
)

type Worker struct {
	Command     []string
	MaxParallel int
}

type Config struct {
	Repo          string
	Trusted       []string
	Token         string
	Checkout      string
	Worker        Worker
	Listen        string
	Forward       bool
	ForwardUser   string
	WebhookSecret string
	Tasks         []decide.Task
	PRBody        string
}

type file struct {
	Repo        string   `yaml:"repo"`
	Trusted     []string `yaml:"trusted"`
	Checkout    string   `yaml:"checkout"`
	Listen      string   `yaml:"listen"`
	Forward     bool     `yaml:"forward"`
	ForwardUser string   `yaml:"forward_user"`
	Worker      struct {
		Command     []string `yaml:"command"`
		MaxParallel int      `yaml:"max_parallel"`
	} `yaml:"worker"`
	Tasks  []string `yaml:"tasks"`
	PRBody string   `yaml:"pr_body"`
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
	if secret == "" {
		return nil, errors.New("RATCHET_WEBHOOK_SECRET unset or empty — ratchet is driven by webhook deliveries; set the secret and point a repository webhook at the listener, or set forward: true for local use")
	}
	if f.Forward && f.ForwardUser == "" {
		return nil, errors.New("forward: forward_user missing")
	}
	var tasks []decide.Task
	for _, p := range f.Tasks {
		if !filepath.IsAbs(p) {
			p = filepath.Join(filepath.Dir(path), p)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("tasks: %w", err)
		}
		var t decide.Task
		if err := yaml.Unmarshal(data, &t); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if t.Title == "" {
			return nil, fmt.Errorf("%s: title missing", p)
		}
		if t.Every != "day" && t.Every != "week" && t.Every != "month" {
			return nil, fmt.Errorf("%s: every must be day, week or month, not %q", p, t.Every)
		}
		tasks = append(tasks, t)
	}
	if f.PRBody != "" {
		if !filepath.IsAbs(f.PRBody) {
			f.PRBody = filepath.Join(filepath.Dir(path), f.PRBody)
		}
		info, err := os.Stat(f.PRBody)
		if err != nil {
			return nil, fmt.Errorf("pr_body: %w", err)
		}
		if info.IsDir() || info.Mode().Perm()&0o111 == 0 {
			return nil, fmt.Errorf("pr_body: %s is not an executable file", f.PRBody)
		}
	}

	c := &Config{
		Repo:          f.Repo,
		Trusted:       f.Trusted,
		Token:         token,
		Checkout:      f.Checkout,
		Worker:        Worker{Command: f.Worker.Command, MaxParallel: f.Worker.MaxParallel},
		Listen:        f.Listen,
		Forward:       f.Forward,
		ForwardUser:   f.ForwardUser,
		WebhookSecret: secret,
		Tasks:         tasks,
		PRBody:        f.PRBody,
	}
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.Worker.MaxParallel == 0 {
		c.Worker.MaxParallel = 4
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
