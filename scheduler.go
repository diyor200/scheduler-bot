package main

import (
	"log"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type Scheduler struct {
	bot    *tgbotapi.BotAPI
	db     *DB
	reload chan struct{}
}

func NewScheduler(bot *tgbotapi.BotAPI, db *DB) *Scheduler {
	return &Scheduler{
		bot:    bot,
		db:     db,
		reload: make(chan struct{}, 1),
	}
}

// Reload signals the scheduler to re-check schedules (called after add/delete)
func (s *Scheduler) Reload() {
	select {
	case s.reload <- struct{}{}:
	default:
	}
}

func (s *Scheduler) Start() {
	go s.loop()
}

func (s *Scheduler) loop() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	// Run once immediately on start
	s.check()

	for {
		select {
		case <-ticker.C:
			s.check()
		case <-s.reload:
			s.check()
		}
	}
}

func (s *Scheduler) check() {
	now := time.Now()

	schedules, err := s.db.GetAllSchedules()
	if err != nil {
		log.Printf("scheduler: failed to load schedules: %v", err)
		return
	}

	for _, sched := range schedules {
		if s.shouldFire(sched, now) {
			s.fire(sched, now)
		}
	}
}

// shouldFire returns true if the schedule should fire right now.
// It fires if:
//   - current hour:minute matches sched.Hour:sched.Minute (within the minute window)
//   - current weekday is in sched.Weekdays
//   - it hasn't fired yet today
func (s *Scheduler) shouldFire(sched *Schedule, now time.Time) bool {
	// Check weekday
	if !containsWeekday(sched.Weekdays, now.Weekday()) {
		return false
	}

	// Check hour/minute window (within same minute)
	if now.Hour() != sched.Hour || now.Minute() != sched.Minute {
		return false
	}

	// Check it hasn't been sent today already
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if sched.LastSentAt != nil && sched.LastSentAt.After(today) {
		return false
	}

	return true
}

func (s *Scheduler) fire(sched *Schedule, now time.Time) {
	msg := tgbotapi.NewMessage(sched.GroupID, sched.Message)
	msg.ParseMode = tgbotapi.ModeMarkdown

	if _, err := s.bot.Send(msg); err != nil {
		log.Printf("scheduler: failed to send message to group %d (schedule %d): %v",
			sched.GroupID, sched.ID, err)
		return
	}

	log.Printf("scheduler: fired schedule %d → group %d (%s)", sched.ID, sched.GroupID, sched.GroupTitle)

	if err := s.db.UpdateLastSent(sched.ID, now); err != nil {
		log.Printf("scheduler: failed to update last_sent for schedule %d: %v", sched.ID, err)
	}
}

func containsWeekday(days []time.Weekday, target time.Weekday) bool {
	for _, d := range days {
		if d == target {
			return true
		}
	}
	return false
}
