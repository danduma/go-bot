package service

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"go-bot/internal/team/domain"
)

var quotedRoom = regexp.MustCompile(`(?s)<quoted_room_history>.*?(?:</quoted_room_history>|$)`)

// mentionProse excludes fenced/indented code, block quotes, inline code and
// quoted strings. Mentions are an explicit address, not a semantic classifier.
func mentionProse(text string) string {
	text = quotedRoom.ReplaceAllString(text, "")
	var out strings.Builder
	fence := ""
	for _, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			marker := trim[:3]
			if fence == "" {
				fence = marker
			} else if fence == marker {
				fence = ""
			}
			out.WriteByte('\n')
			continue
		}
		if fence != "" || strings.HasPrefix(trim, ">") || strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			out.WriteByte('\n')
			continue
		}
		quote := rune(0)
		for _, r := range line {
			if quote != 0 {
				if r == quote {
					quote = 0
				}
				out.WriteByte(' ')
				continue
			}
			switch r {
			case '`', '"':
				quote = r
				out.WriteByte(' ')
			case '“':
				quote = '”'
				out.WriteByte(' ')
			default:
				out.WriteRune(r)
			}
		}
		out.WriteByte('\n')
	}
	return out.String()
}

func handoffTargets(st domain.State, cid, speaker, text string) []string {
	prose := strings.ToLower(mentionProse(text))
	counts := map[string]int{}
	members := []domain.Bot{}
	for _, id := range st.Conversations[cid].BotIDs {
		b := st.Bots[id]
		if b.Active {
			members = append(members, b)
			counts[strings.ToLower(b.Name)]++
		}
	}
	sort.Slice(members, func(i, j int) bool { return len(members[i].Name) > len(members[j].Name) })
	out := []string{}
	for _, b := range members {
		if b.ID == speaker || counts[strings.ToLower(b.Name)] != 1 {
			continue
		}
		needle := "@" + strings.ToLower(b.Name)
		for start := 0; start < len(prose); {
			at := strings.Index(prose[start:], needle)
			if at < 0 {
				break
			}
			at += start
			end := at + len(needle)
			start = end
			if at > 0 {
				r, _ := utf8.DecodeLastRuneInString(prose[:at])
				if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("_.@/", r) {
					continue
				}
			}
			if end < len(prose) {
				r, _ := utf8.DecodeRuneInString(prose[end:])
				if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
					continue
				}
			}
			out = append(out, b.ID)
			break
		}
	}
	return out
}

func enqueueHandoffs(st *domain.State, r domain.Run, text, publicID string) []string {
	if st.Team.Archived || st.Conversations[r.ConversationID].Kind != "group" {
		return nil
	}
	from, _ := actor(*st, r.BotID)
	root := ""
	if len(r.Triggers) > 0 {
		root = r.Triggers[0]
	}
	for _, id := range r.MailIDs {
		if m := st.Mail[id]; m.RootPublicMessageID != "" {
			root = m.RootPublicMessageID
			break
		}
	}
	out := []string{}
	for _, id := range handoffTargets(*st, r.ConversationID, r.BotID, text) {
		m := appendMail(st, r.ConversationID, from, id, "message", from.Name+" mentioned you in its final response; continue the original group request:\n"+text, "", root)
		m.SourcePublicMessageID = publicID
		st.Mail[m.ID] = m
		out = append(out, id)
	}
	return out
}
