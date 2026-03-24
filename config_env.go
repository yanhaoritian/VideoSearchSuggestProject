package main

import (
	"os"
	"strconv"
	"strings"
)

func getenv(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func parseFloatEnv(key, def string) float64 {
	v := getenv(key, def)
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		f, _ = strconv.ParseFloat(def, 64)
	}
	return f
}
