# Telegram Notification Scheduler Bot

A Go bot that sends scheduled notifications to Telegram groups. Set it up once — it fires your message every selected day at the exact time you choose.

---

## Features

- ✅ Interactive setup via inline buttons
- ✅ Verifies you're a member of the target group before scheduling
- ✅ Supports custom day combinations (weekdays, weekends, every day, or any single day)
- ✅ Multiple schedules per user, across different groups
- ✅ Persistent storage via SQLite
- ✅ Docker-ready

---

## Quick Start

### 1. Create your bot

1. Open [@BotFather](https://t.me/BotFather) on Telegram
2. Run `/newbot` and follow the steps
3. Copy your **bot token**

### 2. Add the bot to your group(s)

Add the bot to every group you want it to notify. It needs permission to **send messages**. For member-check to work, give it **admin rights** (or at minimum "Read Messages").

### 3. Run with Docker Compose

```bash
git clone <this-repo>
cd tgbot

# Set your token
export TELEGRAM_BOT_TOKEN=your_token_here

docker compose up -d
```

### 3b. Run directly

```bash
go build -o bot .
TELEGRAM_BOT_TOKEN=your_token_here ./bot
```

---

## Usage

1. Open a **private chat** with your bot
2. Send `/start` or `/new`
3. Follow the 4-step wizard:
   - **Step 1** — Type your notification message
   - **Step 2** — Choose the target group (bot must be a member)
   - **Step 3** — Enter the time in `HH:MM` format (24-hour)
   - **Step 4** — Choose which days of the week
4. Confirm — the schedule is active immediately

### Commands

| Command   | Description                          |
|-----------|--------------------------------------|
| `/start`  | Begin creating a new schedule        |
| `/new`    | Same as /start                       |
| `/list`   | View and delete your schedules       |
| `/cancel` | Cancel the current setup in progress |
| `/help`   | Show the help message                |

---

## Example Use Case

> Daily standup reminder at 09:55, Monday–Friday, in the #dev-team group

- Message: `🔔 Daily standup in 5 minutes! Join the call.`
- Group: `dev-team`
- Time: `09:55`
- Days: `Weekdays (Mon–Fri)`

---

## Architecture

```
main.go       – entry point, wires everything together
handler.go    – Telegram update handling, conversation state machine
scheduler.go  – background goroutine, fires messages at the right time
session.go    – in-memory per-user session state (setup wizard)
db.go         – SQLite persistence (schedules)
```

The scheduler polls every 30 seconds and fires any schedule whose `hour:minute` matches the current time, on the correct weekday, and hasn't been sent today yet.

---

## Environment Variables

| Variable              | Required | Default              | Description              |
|-----------------------|----------|----------------------|--------------------------|
| `TELEGRAM_BOT_TOKEN`  | ✅       | —                    | Your bot token           |
| `DB_PATH`             | ❌       | `./scheduler.db`     | Path to the SQLite file  |
| `TZ`                 | ✅       | -                    | Timezone                  |
---

## Notes

- The bot tracks groups automatically: every time a message is sent in a group where the bot is a member, that group is registered. After adding the bot to a new group, send one message there before using `/new`.
- Schedules persist across restarts — they're stored in SQLite.
- The bot operates on the **server's local timezone**. To use a specific timezone with Docker, set `TZ=Asia/Tashkent` in the environment.
