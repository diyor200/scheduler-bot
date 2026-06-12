package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Schedule represents a scheduled notification
type Schedule struct {
	ID          int64
	UserID      int64
	GroupID     int64
	GroupTitle  string
	Message     string
	Hour        int
	Minute      int
	Weekdays    []time.Weekday // which days to send
	CreatedAt   time.Time
	LastSentAt  *time.Time
}

type DB struct {
	conn *sql.DB
}

func NewDB(path string) (*DB, error) {
	conn, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	db := &DB{conn: conn}
	if err := db.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return db, nil
}

func (db *DB) Close() error {
	return db.conn.Close()
}

func (db *DB) migrate() error {
	_, err := db.conn.Exec(`
		CREATE TABLE IF NOT EXISTS schedules (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id     INTEGER NOT NULL,
			group_id    INTEGER NOT NULL,
			group_title TEXT    NOT NULL,
			message     TEXT    NOT NULL,
			hour        INTEGER NOT NULL,
			minute      INTEGER NOT NULL,
			weekdays    TEXT    NOT NULL DEFAULT '[]',
			created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			last_sent_at DATETIME
		);

		CREATE INDEX IF NOT EXISTS idx_schedules_user ON schedules(user_id);
	`)
	return err
}

func (db *DB) InsertSchedule(s *Schedule) (int64, error) {
	wdJSON, err := json.Marshal(weekdaysToInts(s.Weekdays))
	if err != nil {
		return 0, err
	}

	res, err := db.conn.Exec(`
		INSERT INTO schedules (user_id, group_id, group_title, message, hour, minute, weekdays)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		s.UserID, s.GroupID, s.GroupTitle, s.Message, s.Hour, s.Minute, string(wdJSON),
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (db *DB) GetAllSchedules() ([]*Schedule, error) {
	rows, err := db.conn.Query(`
		SELECT id, user_id, group_id, group_title, message, hour, minute, weekdays, created_at, last_sent_at
		FROM schedules`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var schedules []*Schedule
	for rows.Next() {
		s := &Schedule{}
		var wdJSON string
		var lastSent sql.NullTime

		err := rows.Scan(&s.ID, &s.UserID, &s.GroupID, &s.GroupTitle,
			&s.Message, &s.Hour, &s.Minute, &wdJSON, &s.CreatedAt, &lastSent)
		if err != nil {
			return nil, err
		}

		var wdInts []int
		if err := json.Unmarshal([]byte(wdJSON), &wdInts); err == nil {
			s.Weekdays = intsToWeekdays(wdInts)
		}
		if lastSent.Valid {
			s.LastSentAt = &lastSent.Time
		}
		schedules = append(schedules, s)
	}
	return schedules, rows.Err()
}

func (db *DB) GetSchedulesByUser(userID int64) ([]*Schedule, error) {
	rows, err := db.conn.Query(`
		SELECT id, user_id, group_id, group_title, message, hour, minute, weekdays, created_at, last_sent_at
		FROM schedules WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var schedules []*Schedule
	for rows.Next() {
		s := &Schedule{}
		var wdJSON string
		var lastSent sql.NullTime

		err := rows.Scan(&s.ID, &s.UserID, &s.GroupID, &s.GroupTitle,
			&s.Message, &s.Hour, &s.Minute, &wdJSON, &s.CreatedAt, &lastSent)
		if err != nil {
			return nil, err
		}

		var wdInts []int
		if err := json.Unmarshal([]byte(wdJSON), &wdInts); err == nil {
			s.Weekdays = intsToWeekdays(wdInts)
		}
		if lastSent.Valid {
			s.LastSentAt = &lastSent.Time
		}
		schedules = append(schedules, s)
	}
	return schedules, rows.Err()
}

func (db *DB) UpdateLastSent(id int64, t time.Time) error {
	_, err := db.conn.Exec(`UPDATE schedules SET last_sent_at = ? WHERE id = ?`, t, id)
	return err
}

func (db *DB) DeleteSchedule(id int64, userID int64) error {
	_, err := db.conn.Exec(`DELETE FROM schedules WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// helpers
func weekdaysToInts(wds []time.Weekday) []int {
	ints := make([]int, len(wds))
	for i, w := range wds {
		ints[i] = int(w)
	}
	return ints
}

func intsToWeekdays(ints []int) []time.Weekday {
	wds := make([]time.Weekday, len(ints))
	for i, v := range ints {
		wds[i] = time.Weekday(v)
	}
	return wds
}
