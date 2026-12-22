package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type DB struct {
	conn *sql.DB
}

func Open(dbPath string) (*DB, error) {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create db directory %s: %w", dir, err)
	}

	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite db at %s: %w", dbPath, err)
	}

	// Recommended SQLite pragmas for high reliability and concurrency
	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA busy_timeout = 5000;",
	}
	for _, pragma := range pragmas {
		if _, err := conn.Exec(pragma); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("failed to execute pragma '%s': %w", pragma, err)
		}
	}

	d := &DB{conn: conn}
	if err := d.migrate(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("failed to run migrations: %w", err)
	}

	return d, nil
}

func (d *DB) Close() error {
	return d.conn.Close()
}

func (d *DB) migrate() error {
	query := `
	CREATE TABLE IF NOT EXISTS service_states (
		service_name TEXT PRIMARY KEY,
		last_event_id INTEGER NOT NULL DEFAULT 0,
		updated_at DATETIME NOT NULL
	);

	CREATE TABLE IF NOT EXISTS notification_logs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		service_name TEXT NOT NULL,
		event_id INTEGER NOT NULL,
		event_type TEXT NOT NULL,
		title TEXT,
		content TEXT,
		sent_at DATETIME NOT NULL,
		UNIQUE(service_name, event_id)
	);

	CREATE TABLE IF NOT EXISTS project_topics (
		project_id INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		thread_id INTEGER NOT NULL,
		created_at DATETIME NOT NULL
	);

	CREATE TABLE IF NOT EXISTS sent_attachments (
		attachment_id INTEGER PRIMARY KEY,
		sent_at DATETIME NOT NULL
	);

	CREATE TABLE IF NOT EXISTS dwm_tasks (
		task_id TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		first_message_id INTEGER NOT NULL DEFAULT 0,
		notified_at DATETIME NOT NULL,
		last_remind_at DATETIME NOT NULL,
		submitted_at DATETIME
	);

	CREATE TABLE IF NOT EXISTS dwm_messages (
		message_id INTEGER PRIMARY KEY,
		task_id TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS service_runs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		service_name TEXT NOT NULL,
		status TEXT NOT NULL,
		items_processed INTEGER NOT NULL DEFAULT 0,
		error_message TEXT,
		duration_ms INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME NOT NULL
	);
	`
	_, err := d.conn.Exec(query)
	return err
}

// GetLastEventID returns the last recorded event ID for a given service. Returns 0 if none exists.
func (d *DB) GetLastEventID(serviceName string) (int64, error) {
	var lastID int64
	err := d.conn.QueryRow("SELECT last_event_id FROM service_states WHERE service_name = ?", serviceName).Scan(&lastID)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return lastID, nil
}

// SetLastEventID updates or inserts the last recorded event ID for a given service.
func (d *DB) SetLastEventID(serviceName string, lastID int64) error {
	query := `
	INSERT INTO service_states (service_name, last_event_id, updated_at)
	VALUES (?, ?, ?)
	ON CONFLICT(service_name) DO UPDATE SET
		last_event_id = excluded.last_event_id,
		updated_at = excluded.updated_at;
	`
	_, err := d.conn.Exec(query, serviceName, lastID, time.Now())
	return err
}

// IsNotificationSent checks whether an event has already been sent to Telegram.
func (d *DB) IsNotificationSent(serviceName string, eventID int64) (bool, error) {
	var count int
	err := d.conn.QueryRow(
		"SELECT COUNT(*) FROM notification_logs WHERE service_name = ? AND event_id = ?",
		serviceName, eventID,
	).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// RecordNotification records a sent notification in the log.
func (d *DB) RecordNotification(serviceName string, eventID int64, eventType, title, content string) error {
	query := `
	INSERT OR IGNORE INTO notification_logs (service_name, event_id, event_type, title, content, sent_at)
	VALUES (?, ?, ?, ?, ?, ?);
	`
	_, err := d.conn.Exec(query, serviceName, eventID, eventType, title, content, time.Now())
	return err
}

// RecordRun logs an execution of a service run.
func (d *DB) RecordRun(serviceName, status string, itemsProcessed int, errorMsg string, durationMs int64) error {
	query := `
	INSERT INTO service_runs (service_name, status, items_processed, error_message, duration_ms, created_at)
	VALUES (?, ?, ?, ?, ?, ?);
	`
	_, err := d.conn.Exec(query, serviceName, status, itemsProcessed, errorMsg, durationMs, time.Now())
	return err
}

// GetProjectTopic returns the forum thread bound to a project. ok is false when none exists yet.
func (d *DB) GetProjectTopic(projectID int64) (threadID int64, ok bool, err error) {
	err = d.conn.QueryRow("SELECT thread_id FROM project_topics WHERE project_id = ?", projectID).Scan(&threadID)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return threadID, true, nil
}

// SaveProjectTopic binds a project to its forum thread.
func (d *DB) SaveProjectTopic(projectID int64, name string, threadID int64) error {
	_, err := d.conn.Exec(
		"INSERT OR REPLACE INTO project_topics (project_id, name, thread_id, created_at) VALUES (?, ?, ?, ?)",
		projectID, name, threadID, time.Now(),
	)
	return err
}

// CountProjectTopics reports how many projects already have a topic.
func (d *DB) CountProjectTopics() (int, error) {
	var n int
	err := d.conn.QueryRow("SELECT COUNT(*) FROM project_topics").Scan(&n)
	return n, err
}

// DeleteProjectTopic forgets the topic bound to a project, e.g. after it was deleted in Telegram.
func (d *DB) DeleteProjectTopic(projectID int64) error {
	_, err := d.conn.Exec("DELETE FROM project_topics WHERE project_id = ?", projectID)
	return err
}

// IsAttachmentSent reports whether an attachment was already forwarded, so a task that is
// reassigned later does not send its files again.
func (d *DB) IsAttachmentSent(attachmentID int64) (bool, error) {
	var n int
	err := d.conn.QueryRow("SELECT COUNT(*) FROM sent_attachments WHERE attachment_id = ?", attachmentID).Scan(&n)
	return n > 0, err
}

// RecordAttachmentSent marks an attachment as forwarded.
func (d *DB) RecordAttachmentSent(attachmentID int64) error {
	_, err := d.conn.Exec("INSERT OR IGNORE INTO sent_attachments (attachment_id, sent_at) VALUES (?, ?)", attachmentID, time.Now())
	return err
}

// DwmTask is a Daily Work Monitoring task the bot has announced.
type DwmTask struct {
	TaskID         string
	Kind           string
	FirstMessageID int64
	LastRemindAt   time.Time
	Submitted      bool
}

// GetDwmTask returns the announced task with the given id.
func (d *DB) GetDwmTask(taskID string) (DwmTask, bool, error) {
	var t DwmTask
	var submitted sql.NullTime
	err := d.conn.QueryRow(`SELECT task_id, kind, first_message_id, last_remind_at, submitted_at FROM dwm_tasks WHERE task_id = ?`, taskID).
		Scan(&t.TaskID, &t.Kind, &t.FirstMessageID, &t.LastRemindAt, &submitted)
	if err == sql.ErrNoRows {
		return DwmTask{}, false, nil
	}
	if err != nil {
		return DwmTask{}, false, err
	}
	t.Submitted = submitted.Valid
	return t, true, nil
}

// SaveDwmTask records a newly announced task and the message that announced it.
func (d *DB) SaveDwmTask(taskID, kind string, messageID int64) error {
	now := time.Now()
	if _, err := d.conn.Exec(`INSERT OR REPLACE INTO dwm_tasks (task_id, kind, first_message_id, notified_at, last_remind_at) VALUES (?, ?, ?, ?, ?)`,
		taskID, kind, messageID, now, now); err != nil {
		return err
	}
	return d.RecordDwmMessage(messageID, taskID)
}

// RecordDwmMessage links a bot message to a task so a reply to it can be matched.
func (d *DB) RecordDwmMessage(messageID int64, taskID string) error {
	if messageID == 0 {
		return nil
	}
	_, err := d.conn.Exec(`INSERT OR REPLACE INTO dwm_messages (message_id, task_id) VALUES (?, ?)`, messageID, taskID)
	return err
}

// DwmTaskIDByMessage returns the task a bot message belongs to.
func (d *DB) DwmTaskIDByMessage(messageID int64) (string, bool, error) {
	var id string
	err := d.conn.QueryRow(`SELECT task_id FROM dwm_messages WHERE message_id = ?`, messageID).Scan(&id)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return id, err == nil, err
}

// TouchDwmRemind stores the time of the latest reminder.
func (d *DB) TouchDwmRemind(taskID string) error {
	_, err := d.conn.Exec(`UPDATE dwm_tasks SET last_remind_at = ? WHERE task_id = ?`, time.Now(), taskID)
	return err
}

// MarkDwmSubmitted stops reminders for a task.
func (d *DB) MarkDwmSubmitted(taskID string) error {
	_, err := d.conn.Exec(`UPDATE dwm_tasks SET submitted_at = ? WHERE task_id = ?`, time.Now(), taskID)
	return err
}
