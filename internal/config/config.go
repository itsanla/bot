package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Port                     string
	DBPath                   string
	TelegramBotToken         string
	TelegramChatID           int64
	ActiveCollabURL          string
	ActiveCollabToken        string
	ActiveCollabPollInterval time.Duration
	QuietHoursStart          int
	QuietHoursEnd            int
	Timezone                 string
	HermesWebhookURL         string
	HermesWebhookSecret      string

	// Daily Work Monitoring (AlurKerja): enabled when CamundaURL and DwmChatID are set.
	CamundaURL      string
	CamundaUser     string
	CamundaPassword string
	DwmEmail        string
	DwmProcessKey   string
	DwmTenantID     string
	DwmChatID       int64
	DwmStartHour    int
	DwmEndHour      int
	DwmInterval     time.Duration
	DwmRemindEvery  time.Duration
}

func Load() (*Config, error) {
	// Try loading .env if present (ignore error if running in docker where env vars are injected directly)
	_ = godotenv.Load()

	port := getEnv("PORT", "5005")
	dbPath := getEnv("DB_PATH", "./data/bot.db")
	tgToken := os.Getenv("TELEGRAM_BOT_TOKEN")
	if tgToken == "" {
		return nil, fmt.Errorf("TELEGRAM_BOT_TOKEN is required")
	}

	tgChatIDStr := os.Getenv("TELEGRAM_CHAT_ID")
	if tgChatIDStr == "" {
		return nil, fmt.Errorf("TELEGRAM_CHAT_ID is required")
	}
	tgChatID, err := strconv.ParseInt(tgChatIDStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid TELEGRAM_CHAT_ID: %w", err)
	}

	acURL := getEnv("ACTIVECOLLAB_URL", "https://collab.javan.co.id")
	acToken := os.Getenv("ACTIVECOLLAB_TOKEN")

	pollIntervalStr := getEnv("ACTIVECOLLAB_POLL_INTERVAL", "30s")
	pollInterval, err := time.ParseDuration(pollIntervalStr)
	if err != nil {
		pollInterval = 30 * time.Second
	}

	quietStartStr := getEnv("QUIET_HOURS_START", "23")
	quietStart, err := strconv.Atoi(quietStartStr)
	if err != nil {
		quietStart = 23
	}

	quietEndStr := getEnv("QUIET_HOURS_END", "6")
	quietEnd, err := strconv.Atoi(quietEndStr)
	if err != nil {
		quietEnd = 6
	}

	timezone := getEnv("TIMEZONE", "Asia/Jakarta")

	hermesURL := os.Getenv("HERMES_WEBHOOK_URL")
	hermesSecret := os.Getenv("HERMES_WEBHOOK_SECRET")
	if hermesURL != "" && hermesSecret == "" {
		return nil, fmt.Errorf("HERMES_WEBHOOK_SECRET is required when HERMES_WEBHOOK_URL is set")
	}

	dwmChatID := int64(0)
	if v := os.Getenv("DWM_CHAT_ID"); v != "" {
		dwmChatID, err = strconv.ParseInt(v, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid DWM_CHAT_ID: %w", err)
		}
	}
	camundaURL := os.Getenv("CAMUNDA_URL")
	if camundaURL != "" && (dwmChatID == 0 || os.Getenv("CAMUNDA_USER") == "" || os.Getenv("CAMUNDA_PASSWORD") == "" || os.Getenv("DWM_EMAIL") == "") {
		return nil, fmt.Errorf("CAMUNDA_URL requires CAMUNDA_USER, CAMUNDA_PASSWORD, DWM_EMAIL and DWM_CHAT_ID")
	}
	dwmInterval, err := time.ParseDuration(getEnv("DWM_POLL_INTERVAL", "1m"))
	if err != nil || dwmInterval <= 0 {
		dwmInterval = time.Minute
	}
	dwmRemind, err := time.ParseDuration(getEnv("DWM_REMIND_EVERY", "15m"))
	if err != nil {
		dwmRemind = 15 * time.Minute
	}
	dwmStart, err := strconv.Atoi(getEnv("DWM_START_HOUR", "7"))
	if err != nil {
		dwmStart = 7
	}
	dwmEnd, err := strconv.Atoi(getEnv("DWM_END_HOUR", "20"))
	if err != nil {
		dwmEnd = 20
	}

	return &Config{
		Port:                     port,
		DBPath:                   dbPath,
		TelegramBotToken:         tgToken,
		TelegramChatID:           tgChatID,
		ActiveCollabURL:          acURL,
		ActiveCollabToken:        acToken,
		ActiveCollabPollInterval: pollInterval,
		QuietHoursStart:          quietStart,
		QuietHoursEnd:            quietEnd,
		Timezone:                 timezone,
		HermesWebhookURL:         hermesURL,
		HermesWebhookSecret:      hermesSecret,
		CamundaURL:               camundaURL,
		CamundaUser:              os.Getenv("CAMUNDA_USER"),
		CamundaPassword:          os.Getenv("CAMUNDA_PASSWORD"),
		DwmEmail:                 os.Getenv("DWM_EMAIL"),
		DwmProcessKey:            getEnv("DWM_PROCESS_KEY", "Work---Daily-Report-BBO6P"),
		DwmTenantID:              getEnv("DWM_TENANT_ID", "cd62b784-2bcf-4521-b887-c057bd7ce590"),
		DwmChatID:                dwmChatID,
		DwmStartHour:             dwmStart,
		DwmEndHour:               dwmEnd,
		DwmInterval:              dwmInterval,
		DwmRemindEvery:           dwmRemind,
	}, nil
}

func getEnv(key, defaultVal string) string {
	if val, ok := os.LookupEnv(key); ok && val != "" {
		return val
	}
	return defaultVal
}
