package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

type productConfig struct {
	URL       string `yaml:"url"`
	Email     string `yaml:"email"`
	TokenEnv  string `yaml:"token_env"`
	TokenFile string `yaml:"token_file"`
}

// issueDefaults maps project key -> issue type name or ID -> field -> value.
// Values are sent to Jira as-is when the caller does not set the field.
type issueDefaults map[string]map[string]map[string]any

type jiraConfig struct {
	productConfig `yaml:",inline"`
	Defaults      issueDefaults `yaml:"defaults"`
}

type config struct {
	Jira       *jiraConfig    `yaml:"jira"`
	Confluence *productConfig `yaml:"confluence"`
	Server     struct {
		Transport string `yaml:"transport"`
		Listen    string `yaml:"listen"`
	} `yaml:"server"`
}

func expandHome(path string) (string, error) {
	if !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, path[2:]), nil
}

func loadConfig(path string) (config, error) {
	var cfg config
	path, err := expandHome(path)
	if err != nil {
		return cfg, err
	}
	file, err := os.Open(path)
	if err != nil {
		return cfg, err
	}
	defer file.Close()

	cfg.Server.Transport = "stdio"
	cfg.Server.Listen = "127.0.0.1:8788"
	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("config: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return cfg, errors.New("config must be a single YAML document")
	}
	if cfg.Jira == nil && cfg.Confluence == nil {
		return cfg, errors.New("configure jira, confluence, or both")
	}
	return cfg, nil
}

func (cfg productConfig) token() (string, error) {
	if (cfg.TokenEnv == "") == (cfg.TokenFile == "") {
		return "", errors.New("configure exactly one of token_env or token_file")
	}
	var token string
	if cfg.TokenEnv != "" {
		token = os.Getenv(cfg.TokenEnv)
	} else {
		path, err := expandHome(cfg.TokenFile)
		if err != nil {
			return "", err
		}
		file, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("open token file: %w", err)
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return "", fmt.Errorf("stat token file: %w", err)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&^0600 != 0 {
			return "", errors.New("token file must be a regular file with permissions 0600 or stricter")
		}
		data, err := io.ReadAll(file)
		if err != nil {
			return "", fmt.Errorf("read token file: %w", err)
		}
		token = string(data)
	}
	token = strings.TrimSpace(token)
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", errors.New("API token must be a nonempty value without whitespace")
	}
	return token, nil
}
