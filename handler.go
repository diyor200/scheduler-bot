package main

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// groupInfo is cached when the bot receives a message in a group
type groupInfo struct {
	ID    int64
	Title string
}

type Handler struct {
	bot       *tgbotapi.BotAPI
	db        *DB
	scheduler *Scheduler
	sessions  *SessionStore

	// groups the bot is member of (populated at runtime)
	knownGroups map[int64]string // id → title
}

func NewHandler(bot *tgbotapi.BotAPI, db *DB, scheduler *Scheduler) *Handler {
	return &Handler{
		bot:         bot,
		db:          db,
		scheduler:   scheduler,
		sessions:    NewSessionStore(),
		knownGroups: make(map[int64]string),
	}
}

func (h *Handler) Run() {
	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	updates := h.bot.GetUpdatesChan(u)

	for update := range updates {
		// Track group memberships passively
		if update.Message != nil && update.Message.Chat.IsGroup() || update.Message != nil && update.Message.Chat.IsSuperGroup() {
			h.knownGroups[update.Message.Chat.ID] = update.Message.Chat.Title
		}

		if update.CallbackQuery != nil {
			h.handleCallback(update.CallbackQuery)
			continue
		}

		if update.Message != nil {
			h.handleMessage(update.Message)
		}
	}
}

// ─── Message Handler ───────────────────────────────────────────────────────

func (h *Handler) handleMessage(msg *tgbotapi.Message) {
	// Only handle private chats for setup flow
	if !msg.Chat.IsPrivate() {
		return
	}

	userID := msg.From.ID
	sess := h.sessions.GetOrCreate(userID)

	switch {
	case msg.IsCommand():
		h.handleCommand(msg, sess)

	case sess.Step == StepAwaitMessage:
		h.onReceiveMessage(msg, sess)

	case sess.Step == StepAwaitTime:
		h.onReceiveTime(msg, sess)

	default:
		// Unknown input — show help
		h.send(msg.Chat.ID, "Use /start to create a new scheduled notification, or /list to see your schedules.")
	}
}

func (h *Handler) handleCommand(msg *tgbotapi.Message, sess *Session) {
	switch msg.Command() {
	case "start", "new":
		h.cmdStart(msg, sess)
	case "list":
		h.cmdList(msg)
	case "cancel":
		h.cmdCancel(msg, sess)
	case "help":
		h.cmdHelp(msg)
	default:
		h.send(msg.Chat.ID, "Unknown command. Use /help for available commands.")
	}
}

// ─── Commands ─────────────────────────────────────────────────────────────

func (h *Handler) cmdStart(msg *tgbotapi.Message, sess *Session) {
	sess.Step = StepAwaitMessage
	h.sessions.Set(msg.From.ID, sess)

	text := fmt.Sprintf(
		"👋 Hello, *%s*\\!\n\n"+
			"I can send scheduled notifications to your Telegram groups\\.\n\n"+
			"📝 *Step 1 of 4:* What message should I send?\n\n"+
			"_Type your notification message below:_",
		escapeMarkdown(msg.From.FirstName),
	)
	h.sendMD(msg.Chat.ID, text)
}

func (h *Handler) cmdList(msg *tgbotapi.Message) {
	schedules, err := h.db.GetSchedulesByUser(msg.From.ID)
	if err != nil || len(schedules) == 0 {
		h.send(msg.Chat.ID, "📭 You have no scheduled notifications.\n\nUse /new to create one.")
		return
	}

	var sb strings.Builder
	sb.WriteString("📋 *Your scheduled notifications:*\n\n")

	for _, s := range schedules {
		sb.WriteString(fmt.Sprintf("*#%d* — %s\n", s.ID, escapeMarkdown(s.GroupTitle)))
		sb.WriteString(fmt.Sprintf("  🕐 %02d:%02d  📅 %s\n", s.Hour, s.Minute, weekdayNames(s.Weekdays)))
		sb.WriteString(fmt.Sprintf("  💬 _%s_\n\n", escapeMarkdown(truncate(s.Message, 60))))
	}

	sb.WriteString("To delete: /delete\\_<id>  \\(e\\.g\\. /delete\\_1\\)")
	h.sendMD(msg.Chat.ID, sb.String())

	// Also send delete buttons
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, s := range schedules {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(
				fmt.Sprintf("🗑 Delete #%d (%s)", s.ID, s.GroupTitle),
				fmt.Sprintf("del:%d", s.ID),
			),
		))
	}
	keyboard := tgbotapi.NewInlineKeyboardMarkup(rows...)
	reply := tgbotapi.NewMessage(msg.Chat.ID, "Manage your schedules:")
	reply.ReplyMarkup = keyboard
	h.bot.Send(reply)
}

func (h *Handler) cmdCancel(msg *tgbotapi.Message, sess *Session) {
	sess.Step = StepIdle
	h.sessions.Set(msg.From.ID, sess)
	h.send(msg.Chat.ID, "❌ Cancelled. Use /new to start again.")
}

func (h *Handler) cmdHelp(msg *tgbotapi.Message) {
	text := "🤖 *Notification Scheduler Bot*\n\n" +
		"*Commands:*\n" +
		"/new — Create a new scheduled notification\n" +
		"/list — View all your schedules\n" +
		"/cancel — Cancel current setup\n" +
		"/help — Show this message\n\n" +
		"*How it works:*\n" +
		"1\\. Set your message text\n" +
		"2\\. Choose the group to notify\n" +
		"3\\. Set the time \\(HH:MM\\)\n" +
		"4\\. Choose which days of the week\n\n" +
		"The bot will send your message every selected day at the chosen time\\."
	h.sendMD(msg.Chat.ID, text)
}

// ─── Setup Flow Steps ─────────────────────────────────────────────────────

func (h *Handler) onReceiveMessage(msg *tgbotapi.Message, sess *Session) {
	if strings.TrimSpace(msg.Text) == "" {
		h.send(msg.Chat.ID, "Please send a non-empty message.")
		return
	}

	sess.Message = msg.Text
	sess.Step = StepAwaitGroup
	h.sessions.Set(msg.From.ID, sess)

	h.askGroup(msg.Chat.ID, msg.From.ID)
}

func (h *Handler) askGroup(chatID int64, userID int64) {
	if len(h.knownGroups) == 0 {
		h.sendMD(chatID,
			"⚠️ *No groups found\\!*\n\n"+
				"I need to be a member of at least one group\\.\n\n"+
				"👉 *Add me to a group*, send any message there, then use /new again\\.")
		sess := h.sessions.GetOrCreate(userID)
		sess.Step = StepIdle
		h.sessions.Set(userID, sess)
		return
	}

	var rows [][]tgbotapi.InlineKeyboardButton
	for id, title := range h.knownGroups {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(
				"👥 "+title,
				fmt.Sprintf("grp:%d", id),
			),
		))
	}

	keyboard := tgbotapi.NewInlineKeyboardMarkup(rows...)
	reply := tgbotapi.NewMessage(chatID, "📍 *Step 2 of 4:* Select the group to notify:")
	reply.ParseMode = tgbotapi.ModeMarkdown
	reply.ReplyMarkup = keyboard
	h.bot.Send(reply)
}

func (h *Handler) onGroupChosen(query *tgbotapi.CallbackQuery, groupID int64) {
	userID := query.From.ID
	sess := h.sessions.GetOrCreate(userID)

	if sess.Step != StepAwaitGroup {
		h.answerCallback(query.ID, "Please start over with /new")
		return
	}

	// Check if user is a member of the selected group
	member, err := h.bot.GetChatMember(tgbotapi.GetChatMemberConfig{
		ChatConfigWithUser: tgbotapi.ChatConfigWithUser{
			ChatID: groupID,
			UserID: userID,
		},
	})
	if err != nil {
		log.Printf("GetChatMember error: %v", err)
		h.answerCallback(query.ID, "❌ Could not verify your membership. Make sure I have admin rights.")
		return
	}

	status := member.Status
	if status == "left" || status == "kicked" || status == "restricted" {
		h.answerCallback(query.ID, "❌ You are not a member of this group.")
		h.sendMD(query.Message.Chat.ID, "⛔ You must be a member of the group to schedule notifications for it\\.")
		return
	}

	groupTitle := h.knownGroups[groupID]
	sess.GroupID = groupID
	sess.GroupTitle = groupTitle
	sess.Step = StepAwaitTime
	h.sessions.Set(userID, sess)

	h.answerCallback(query.ID, "✅ Group selected!")

	text := fmt.Sprintf(
		"✅ Group: *%s*\n\n"+
			"🕐 *Step 3 of 4:* What time should I send the message?\n\n"+
			"Send the time in *HH:MM* format \\(24\\-hour\\)\\.\n"+
			"_Examples: `09:00`, `14:30`, `18:00`_",
		escapeMarkdown(groupTitle),
	)
	h.sendMD(query.Message.Chat.ID, text)
}

func (h *Handler) onReceiveTime(msg *tgbotapi.Message, sess *Session) {
	parts := strings.SplitN(strings.TrimSpace(msg.Text), ":", 2)
	if len(parts) != 2 {
		h.send(msg.Chat.ID, "⚠️ Invalid format. Please send time as HH:MM (e.g. 09:00)")
		return
	}

	hour, err1 := strconv.Atoi(parts[0])
	minute, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		h.send(msg.Chat.ID, "⚠️ Invalid time. Use HH:MM with valid values (e.g. 09:00)")
		return
	}

	sess.Hour = hour
	sess.Minute = minute
	sess.Step = StepAwaitDays
	h.sessions.Set(msg.From.ID, sess)

	h.askDays(msg.Chat.ID, sess)
}

func (h *Handler) askDays(chatID int64, sess *Session) {
	type preset struct {
		label string
		days  []time.Weekday
		key   string
	}

	presets := []preset{
		{"📅 Every day", []time.Weekday{0, 1, 2, 3, 4, 5, 6}, "everyday"},
		{"💼 Weekdays (Mon–Fri)", []time.Weekday{1, 2, 3, 4, 5}, "weekdays"},
		{"🎉 Weekends (Sat–Sun)", []time.Weekday{0, 6}, "weekends"},
		{"🔵 Monday", []time.Weekday{1}, "mon"},
		{"🔵 Tuesday", []time.Weekday{2}, "tue"},
		{"🔵 Wednesday", []time.Weekday{3}, "wed"},
		{"🔵 Thursday", []time.Weekday{4}, "thu"},
		{"🔵 Friday", []time.Weekday{5}, "fri"},
		{"🟣 Saturday", []time.Weekday{6}, "sat"},
		{"🟣 Sunday", []time.Weekday{0}, "sun"},
	}

	var rows [][]tgbotapi.InlineKeyboardButton
	for _, p := range presets {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(p.label, "days:"+p.key),
		))
	}

	keyboard := tgbotapi.NewInlineKeyboardMarkup(rows...)
	reply := tgbotapi.NewMessage(chatID,
		fmt.Sprintf("📅 *Step 4 of 4:* Which days should I send at *%02d:%02d*?", sess.Hour, sess.Minute))
	reply.ParseMode = tgbotapi.ModeMarkdown
	reply.ReplyMarkup = keyboard
	h.bot.Send(reply)
}

func (h *Handler) onDaysChosen(query *tgbotapi.CallbackQuery, daysKey string) {
	userID := query.From.ID
	sess := h.sessions.GetOrCreate(userID)

	if sess.Step != StepAwaitDays {
		h.answerCallback(query.ID, "Please start over with /new")
		return
	}

	var weekdays []time.Weekday
	switch daysKey {
	case "everyday":
		weekdays = []time.Weekday{0, 1, 2, 3, 4, 5, 6}
	case "weekdays":
		weekdays = []time.Weekday{1, 2, 3, 4, 5}
	case "weekends":
		weekdays = []time.Weekday{0, 6}
	case "mon":
		weekdays = []time.Weekday{time.Monday}
	case "tue":
		weekdays = []time.Weekday{time.Tuesday}
	case "wed":
		weekdays = []time.Weekday{time.Wednesday}
	case "thu":
		weekdays = []time.Weekday{time.Thursday}
	case "fri":
		weekdays = []time.Weekday{time.Friday}
	case "sat":
		weekdays = []time.Weekday{time.Saturday}
	case "sun":
		weekdays = []time.Weekday{time.Sunday}
	default:
		h.answerCallback(query.ID, "Unknown selection")
		return
	}

	sess.Weekdays = weekdays
	h.sessions.Set(userID, sess)

	h.answerCallback(query.ID, "✅ Days selected!")
	h.showConfirmation(query.Message.Chat.ID, userID, sess)
}

func (h *Handler) showConfirmation(chatID int64, userID int64, sess *Session) {
	sess.Step = StepConfirm
	h.sessions.Set(userID, sess)

	text := fmt.Sprintf(
		"✅ *All set\\! Here's your schedule:*\n\n"+
			"💬 *Message:* _%s_\n"+
			"👥 *Group:* %s\n"+
			"🕐 *Time:* %02d:%02d\n"+
			"📅 *Days:* %s\n\n"+
			"Confirm to start sending\\!",
		escapeMarkdown(sess.Message),
		escapeMarkdown(sess.GroupTitle),
		sess.Hour, sess.Minute,
		escapeMarkdown(weekdayNames(sess.Weekdays)),
	)

	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ Confirm", "confirm:yes"),
			tgbotapi.NewInlineKeyboardButtonData("❌ Cancel", "confirm:no"),
		),
	)

	reply := tgbotapi.NewMessage(chatID, text)
	reply.ParseMode = tgbotapi.ModeMarkdownV2
	reply.ReplyMarkup = keyboard
	h.bot.Send(reply)
}

func (h *Handler) onConfirm(query *tgbotapi.CallbackQuery, choice string) {
	userID := query.From.ID
	sess := h.sessions.GetOrCreate(userID)

	if sess.Step != StepConfirm {
		h.answerCallback(query.ID, "Session expired. Use /new to start over.")
		return
	}

	if choice == "no" {
		sess.Step = StepIdle
		h.sessions.Set(userID, sess)
		h.answerCallback(query.ID, "Cancelled")
		h.send(query.Message.Chat.ID, "❌ Schedule cancelled. Use /new to start over.")
		return
	}

	// Save to DB
	id, err := h.db.InsertSchedule(&Schedule{
		UserID:     userID,
		GroupID:    sess.GroupID,
		GroupTitle: sess.GroupTitle,
		Message:    sess.Message,
		Hour:       sess.Hour,
		Minute:     sess.Minute,
		Weekdays:   sess.Weekdays,
	})
	if err != nil {
		log.Printf("InsertSchedule error: %v", err)
		h.answerCallback(query.ID, "Error saving schedule")
		h.send(query.Message.Chat.ID, "❌ Failed to save schedule. Please try again.")
		return
	}

	sess.Step = StepIdle
	h.sessions.Set(userID, sess)
	h.scheduler.Reload()

	h.answerCallback(query.ID, "✅ Schedule saved!")

	text := fmt.Sprintf(
		"🎉 *Schedule #%d created successfully\\!*\n\n"+
			"I will send your message to *%s* every *%s* at *%02d:%02d*\\.\n\n"+
			"Use /list to view or manage your schedules\\.",
		id,
		escapeMarkdown(sess.GroupTitle),
		escapeMarkdown(weekdayNames(sess.Weekdays)),
		sess.Hour, sess.Minute,
	)
	h.sendMD(query.Message.Chat.ID, text)
}

func (h *Handler) onDeleteSchedule(query *tgbotapi.CallbackQuery, schedID int64) {
	userID := query.From.ID

	err := h.db.DeleteSchedule(schedID, userID)
	if err != nil {
		h.answerCallback(query.ID, "Failed to delete")
		return
	}

	h.scheduler.Reload()
	h.answerCallback(query.ID, "🗑 Deleted!")

	// Edit the message to remove the button
	edit := tgbotapi.NewEditMessageText(
		query.Message.Chat.ID,
		query.Message.MessageID,
		fmt.Sprintf("✅ Schedule #%d deleted.", schedID),
	)
	h.bot.Send(edit)
}

// ─── Callback Dispatcher ─────────────────────────────────────────────────

func (h *Handler) handleCallback(query *tgbotapi.CallbackQuery) {
	data := query.Data

	switch {
	case strings.HasPrefix(data, "grp:"):
		idStr := strings.TrimPrefix(data, "grp:")
		groupID, err := strconv.ParseInt(idStr, 10, 64)
		if err == nil {
			h.onGroupChosen(query, groupID)
		}

	case strings.HasPrefix(data, "days:"):
		key := strings.TrimPrefix(data, "days:")
		h.onDaysChosen(query, key)

	case strings.HasPrefix(data, "confirm:"):
		choice := strings.TrimPrefix(data, "confirm:")
		h.onConfirm(query, choice)

	case strings.HasPrefix(data, "del:"):
		idStr := strings.TrimPrefix(data, "del:")
		schedID, err := strconv.ParseInt(idStr, 10, 64)
		if err == nil {
			h.onDeleteSchedule(query, schedID)
		}

	default:
		h.answerCallback(query.ID, "Unknown action")
	}
}

// ─── Helpers ─────────────────────────────────────────────────────────────

func (h *Handler) send(chatID int64, text string) {
	msg := tgbotapi.NewMessage(chatID, text)
	h.bot.Send(msg)
}

func (h *Handler) sendMD(chatID int64, text string) {
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = tgbotapi.ModeMarkdownV2
	if _, err := h.bot.Send(msg); err != nil {
		// Fallback to plain text
		plain := tgbotapi.NewMessage(chatID, stripMarkdown(text))
		h.bot.Send(plain)
	}
}

func (h *Handler) answerCallback(id string, text string) {
	cb := tgbotapi.NewCallback(id, text)
	h.bot.Request(cb)
}

func weekdayNames(days []time.Weekday) string {
	names := map[time.Weekday]string{
		time.Sunday:    "Sun",
		time.Monday:    "Mon",
		time.Tuesday:   "Tue",
		time.Wednesday: "Wed",
		time.Thursday:  "Thu",
		time.Friday:    "Fri",
		time.Saturday:  "Sat",
	}

	// Sorted by weekday number
	ordered := []time.Weekday{1, 2, 3, 4, 5, 6, 0}
	var result []string
	for _, d := range ordered {
		if containsWeekday(days, d) {
			result = append(result, names[d])
		}
	}
	return strings.Join(result, ", ")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// escapeMarkdown escapes MarkdownV2 special characters
func escapeMarkdown(s string) string {
	special := `\_*[]()~` + "`" + `>#+-=|{}.!`
	var sb strings.Builder
	for _, r := range s {
		if strings.ContainsRune(special, r) {
			sb.WriteRune('\\')
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

func stripMarkdown(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if unicode.IsPrint(r) && r != '*' && r != '_' && r != '\\' {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}
