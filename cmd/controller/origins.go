package main

import (
	"os"
	"strings"

	"go-bot/internal/controller"
)

// allowedOrigins reads CONTROLLER_ALLOWED_ORIGINS from the process, then from
// the deployment profile, which config.Load has already validated.
func allowedOrigins(profile string) ([]string, error) {
	const key = "CONTROLLER_ALLOWED_ORIGINS"
	if value, ok := os.LookupEnv(key); ok {
		return controller.ParseOrigins(value)
	}
	if profile == "" {
		profile = ".env"
	}
	data, err := os.ReadFile(profile)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if name, value, ok := strings.Cut(strings.TrimLeft(line, " \t"), "="); ok && name == key {
			return controller.ParseOrigins(value)
		}
	}
	return nil, nil
}
