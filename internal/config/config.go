package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type Worker struct {
	Command     []string
	MaxParallel int
}

type Config struct {
	Repo     string
	Owner    string
	Trusted  []string
	TokenEnv string
	Token    string
	Checkout string
	Worker   Worker
	Backoff  []time.Duration
}

type file struct {
	Repo     string   `yaml:"repo"`
	Owner    string   `yaml:"owner"`
	Trusted  []string `yaml:"trusted"`
	TokenEnv string   `yaml:"token_env"`
	Checkout string   `yaml:"checkout"`
	Worker   struct {
		Command     []string `yaml:"command"`
		MaxParallel int      `yaml:"max_parallel"`
	} `yaml:"worker"`
	Backoff []string `yaml:"backoff"`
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
	token := os.Getenv(f.TokenEnv)
	if f.TokenEnv == "" || token == "" {
		return nil, fmt.Errorf("token_env: environment variable %q is unset or empty", f.TokenEnv)
	}
	if len(f.Worker.Command) == 0 {
		return nil, errors.New("worker.command: empty")
	}

	c := &Config{
		Repo:     f.Repo,
		Owner:    f.Owner,
		Trusted:  f.Trusted,
		TokenEnv: f.TokenEnv,
		Token:    token,
		Checkout: f.Checkout,
		Worker:   Worker{Command: f.Worker.Command, MaxParallel: f.Worker.MaxParallel},
		Backoff:  []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute, time.Hour},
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
	if f.Backoff != nil {
		c.Backoff = make([]time.Duration, len(f.Backoff))
		for i, s := range f.Backoff {
			d, err := time.ParseDuration(s)
			if err != nil {
				return nil, fmt.Errorf("backoff[%d]: %w", i, err)
			}
			c.Backoff[i] = d
		}
	}
	return c, nil
}
