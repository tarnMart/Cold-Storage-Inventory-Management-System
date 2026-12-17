package config

import "os"

type Config struct {
	HTTPAddr, DatabaseURL, RedisAddr, JWTSecret, Timezone string
}

func get(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func Load() Config {
	return Config{
		HTTPAddr:    get("HTTP_ADDR", ":8000"),
		DatabaseURL: get("DATABASE_URL", "postgres://wms:wms@localhost:5432/wms?sslmode=disable"),
		RedisAddr:   os.Getenv("REDIS_ADDR"),
		JWTSecret:   os.Getenv("JWT_SECRET"),
		Timezone:    get("TZ", "Asia/Shanghai"),
	}
}
