package onboarding

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	_ "time/tzdata" // the reminder hour is Swedish time, also in a distroless image

	"github.com/google/uuid"

	"github.com/clbi/tootithr/internal/db/dbq"
)

// Reminders: once a day, from remindHour Swedish time, each assignee gets
// one email listing their open tasks that are due within remindDaysAhead
// days or late. Tasks without an assignee (HR tasks, and manager tasks for
// a person without a manager) go to every HR user. A task is reminded
// about at most once a day (checklist_tasks.reminded_on).
const (
	remindHour      = 7
	remindDaysAhead = 2
	remindEvery     = 15 * time.Minute
)

var stockholm = mustLoad("Europe/Stockholm")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// RemindLoop sends reminders until ctx ends. Without a mailer it does
// nothing; the job restarts when an admin sets up SMTP.
func (s *Service) RemindLoop(ctx context.Context) {
	if s.mailer == nil {
		s.log.Info("onboarding reminders are off: no SMTP server is set up")
		return
	}
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if n, err := s.Remind(ctx); err != nil {
			s.log.Error("onboarding reminders", "error", err)
		} else if n > 0 {
			s.log.Info("onboarding reminders sent", "emails", n)
		}
		t.Reset(remindEvery)
	}
}

type reminderTask struct {
	title, checklist, person string
	checklistID              uuid.UUID
	due                      time.Time
}

// Remind sends today's reminders, if it is time, and returns the number
// of emails sent.
func (s *Service) Remind(ctx context.Context) (int, error) {
	if s.mailer == nil {
		return 0, nil
	}
	now := s.now().In(stockholm)
	if now.Hour() < remindHour {
		return 0, nil
	}
	today := toDate(now)
	q := dbq.New(s.pool)
	rows, err := q.TasksToRemind(ctx, dbq.TasksToRemindParams{Horizon: addDays(today, remindDaysAhead), Today: today})
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	var hr []string
	byEmail := map[string][]reminderTask{}
	taskIDs := map[string][]uuid.UUID{}
	for _, t := range rows {
		to := []string{t.AssigneeEmail}
		if t.AssigneeEmail == "" {
			if hr == nil {
				if hr, err = q.HRUserEmails(ctx); err != nil {
					return 0, err
				}
			}
			to = hr
		}
		for _, email := range to {
			key := strings.ToLower(email)
			byEmail[key] = append(byEmail[key], reminderTask{
				title: t.Title, checklist: t.ChecklistName, person: fullName(t.FirstName, t.LastName),
				checklistID: t.ChecklistID, due: t.DueDate.Time,
			})
			taskIDs[key] = append(taskIDs[key], t.ID)
		}
	}
	emails := make([]string, 0, len(byEmail))
	for e := range byEmail {
		emails = append(emails, e)
	}
	sort.Strings(emails)
	sent := 0
	reminded := map[uuid.UUID]bool{}
	for _, to := range emails {
		subject, body := s.reminderMail(byEmail[to], today.Time)
		if err := s.mailer.Send(ctx, to, subject, body); err != nil {
			s.log.Warn("onboarding reminder not sent", "to", to, "error", err)
			continue
		}
		sent++
		for _, id := range taskIDs[to] {
			reminded[id] = true
		}
	}
	// A task nobody can be told about (no HR user) is not tried again
	// until tomorrow either; the log says why.
	ids := make([]uuid.UUID, 0, len(rows))
	nobody := 0
	for _, t := range rows {
		switch {
		case reminded[t.ID]:
			ids = append(ids, t.ID)
		case t.AssigneeEmail == "" && len(hr) == 0:
			ids = append(ids, t.ID)
			nobody++
		}
	}
	if nobody > 0 {
		s.log.Warn("onboarding tasks without an assignee and no HR user to remind", "tasks", nobody)
	}
	if len(ids) > 0 {
		if err := q.MarkTasksReminded(ctx, dbq.MarkTasksRemindedParams{Today: today, Ids: ids}); err != nil {
			return sent, err
		}
	}
	return sent, nil
}

var swedishMonths = [...]string{"januari", "februari", "mars", "april", "maj", "juni", "juli", "augusti", "september", "oktober", "november", "december"}

func swedishDate(t time.Time) string {
	return fmt.Sprintf("%d %s", t.Day(), swedishMonths[t.Month()-1])
}

func (s *Service) reminderMail(tasks []reminderTask, today time.Time) (subject, body string) {
	late := 0
	for _, t := range tasks {
		if t.due.Before(today) {
			late++
		}
	}
	switch {
	case len(tasks) == 1:
		subject = "Påminnelse: " + tasks[0].title + " (" + tasks[0].person + ")"
	case late > 0:
		subject = fmt.Sprintf("Påminnelse: %d uppgifter i on- och offboarding, %d försenade", len(tasks), late)
	default:
		subject = fmt.Sprintf("Påminnelse: %d uppgifter i on- och offboarding", len(tasks))
	}
	var b strings.Builder
	b.WriteString("Hej!\n\nDu har uppgifter i on- och offboarding som snart ska vara klara:\n\n")
	for _, t := range tasks {
		when := "senast " + swedishDate(t.due)
		switch {
		case t.due.Before(today):
			when = "försenad, skulle vara klar " + swedishDate(t.due)
		case t.due.Equal(today):
			when = "senast i dag"
		}
		fmt.Fprintf(&b, "- %s\n  %s, %s (%s)\n", t.title, t.person, t.checklist, when)
		if s.baseURL != "" {
			fmt.Fprintf(&b, "  %s/onboarding/checklists/%s\n", strings.TrimRight(s.baseURL, "/"), t.checklistID)
		}
	}
	if s.baseURL != "" {
		fmt.Fprintf(&b, "\nAlla dina uppgifter: %s/onboarding/my-tasks\n", strings.TrimRight(s.baseURL, "/"))
	}
	b.WriteString("\nDet här mejlet skickas automatiskt av TootitHR.\n")
	return subject, b.String()
}
