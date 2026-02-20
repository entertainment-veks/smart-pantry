package config

import (
	"os"
	"strings"
)

type Config struct {
	Port          string
	OpenAIAPIKey  string
	OpenAIModel   string
	DBPath        string
	DataDir       string
	PromptsDir    string
	PrefillPantry bool
	DiscountCache bool // set DISCOUNT_CACHE=false to disable (useful for dev)
}

func Load() Config {
	loadDotEnv(".env")

	return Config{
		Port:          getEnv("PORT", "8080"),
		OpenAIAPIKey:  os.Getenv("OPENAI_API_KEY"),
		OpenAIModel:   getEnv("OPENAI_MODEL", "gpt-4o"),
		DBPath:        getEnv("DB_PATH", "data/pantry.db"),
		DataDir:       getEnv("DATA_DIR", "data"),
		PromptsDir:    getEnv("PROMPTS_DIR", "data/prompts"),
		PrefillPantry: getEnv("PREFILL_PANTRY", "false") == "true",
		DiscountCache: getEnv("DISCOUNT_CACHE", "true") == "true",
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// loadDotEnv reads a .env file and sets env vars that are not already set.
func loadDotEnv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		if os.Getenv(key) == "" {
			os.Setenv(key, val)
		}
	}
}
