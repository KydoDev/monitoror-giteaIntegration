package teamboard

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// HumanizeAge returns a short age: "now", "12m", "3h", "5d"
func HumanizeAge(now, t time.Time) string {
	age := now.Sub(t)
	switch {
	case age < time.Minute:
		return "now"
	case age < time.Hour:
		return fmt.Sprintf("%dm", int(age.Minutes()))
	case age < 24*time.Hour:
		return fmt.Sprintf("%dh", int(age.Hours()))
	}
	return fmt.Sprintf("%dd", int(age.Hours()/24))
}

// HumanizeDuration returns a short duration: "45s", "3m", "1h05"
func HumanizeDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh%02d", int(d.Hours()), int(d.Minutes())%60)
}

// DaysUntil counts calendar days from now to due, in the location of now (TZ)
func DaysUntil(now, due time.Time) int {
	due = due.In(now.Location())
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	dueDay := time.Date(due.Year(), due.Month(), due.Day(), 0, 0, 0, 0, now.Location())

	// Round: a day can last 23 or 25 hours on DST changes
	return int(math.Round(dueDay.Sub(today).Hours() / 24))
}

// JoinDetails joins the non-empty parts of a detail with " · "
func JoinDetails(parts ...string) string {
	var kept []string
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " · ")
}

// HumanizeDue returns "due today", "due in 3 days", "2 days overdue", ...
func HumanizeDue(days int) string {
	switch {
	case days == 0:
		return "due today"
	case days == 1:
		return "due tomorrow"
	case days > 1:
		return fmt.Sprintf("due in %d days", days)
	case days == -1:
		return "1 day overdue"
	default:
		return fmt.Sprintf("%d days overdue", -days)
	}
}

// Pluralize returns "1 bug", "2 bugs"
func Pluralize(count int, word string) string {
	if count == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", count, word)
}

// WeeklyCounts counts the dates of each of the last weeks (7 days periods ending now), oldest first
func WeeklyCounts(now time.Time, dates []time.Time, weeks int) []string {
	counts := make([]int, weeks)
	for _, date := range dates {
		age := now.Sub(date)
		if age < 0 {
			age = 0
		}
		week := int(age / (7 * 24 * time.Hour))
		if week < weeks {
			counts[weeks-1-week]++
		}
	}

	values := make([]string, weeks)
	for i, count := range counts {
		values[i] = strconv.Itoa(count)
	}
	return values
}

// HasLabel tells whether labels contain name, case ignored
func HasLabel(labels []string, name string) bool {
	for _, label := range labels {
		if strings.EqualFold(label, name) {
			return true
		}
	}
	return false
}

// DefaultOr returns value, or fallback when value is empty
func DefaultOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
