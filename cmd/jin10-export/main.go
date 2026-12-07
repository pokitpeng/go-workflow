// Export recent text posts from the same Jin10 channel as cmd/tg. Run from the module root.
package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/query"
	"github.com/gotd/td/tg"
	"github.com/joho/godotenv"
)

const channelID int64 = 1693268862 // 金十数据，见 cmd/tg/main.go

type post struct {
	id, date, edited int
	text             string
}

func history(ctx context.Context, api *tg.Client, n int) ([]post, error) {
	var peer *tg.InputPeerChannel
	for _, folder := range []int{0, 1} {
		dialogs := query.GetDialogs(api).FolderID(folder).BatchSize(100).Iter()
		for dialogs.Next(ctx) {
			if p, ok := dialogs.Value().Peer.(*tg.InputPeerChannel); ok && p.ChannelID == channelID {
				peer = p
				break
			}
		}
		if err := dialogs.Err(); err != nil {
			return nil, err
		}
		if peer != nil {
			break
		}
	}
	if peer == nil {
		return nil, errors.New("金十频道不在当前账号的会话列表中")
	}
	seen := make(map[int]bool)
	rows := make([]post, 0, n)
	it := query.Messages(api).GetHistory(peer).BatchSize(100).Iter()
	for len(rows) < n && it.Next(ctx) {
		m, ok := it.Value().Msg.(*tg.Message)
		if !ok || seen[m.ID] || strings.TrimSpace(m.Message) == "" {
			continue
		}
		seen[m.ID] = true
		rows = append(rows, post{m.ID, m.Date, m.EditDate, m.Message})
	}
	if err := it.Err(); err != nil {
		return nil, err
	}
	if len(rows) != n {
		return nil, fmt.Errorf("只找到 %d/%d 条文本消息", len(rows), n)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].date == rows[j].date {
			return rows[i].id < rows[j].id
		}
		return rows[i].date < rows[j].date
	})
	return rows, nil
}

func utc(t int) string {
	if t == 0 {
		return ""
	}
	return time.Unix(int64(t), 0).UTC().Format(time.RFC3339)
}
func save(path string, rows []post) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".jin10-*.csv")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	w := csv.NewWriter(f)
	if err = w.Write([]string{"channel_id", "message_id", "published_at_utc", "edited_at_utc", "text"}); err != nil {
		return err
	}
	for _, r := range rows {
		if err = w.Write([]string{strconv.FormatInt(channelID, 10), strconv.Itoa(r.id), utc(r.date), utc(r.edited), r.text}); err != nil {
			return err
		}
	}
	w.Flush()
	if err = w.Error(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func run() error {
	out := flag.String("out", "jin10_1000.csv", "CSV output path")
	limit := flag.Int("limit", 1000, "number of recent non-empty text posts")
	flag.Parse()
	if *limit < 1 {
		return errors.New("limit must be positive")
	}
	if err := godotenv.Load("bin/.tg.env"); err != nil {
		return err
	}
	id, err := strconv.Atoi(os.Getenv("TG_APP_ID"))
	if err != nil || id <= 0 || os.Getenv("TG_APP_HASH") == "" {
		return errors.New("missing Telegram app configuration")
	}
	p := os.Getenv("TG_SESSION_PATH")
	if p == "" {
		p = "bin/session.json"
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	mem := new(session.StorageMemory)
	if err = mem.StoreSession(ctx, b); err != nil {
		return err
	}
	client := telegram.NewClient(id, os.Getenv("TG_APP_HASH"), telegram.Options{SessionStorage: mem, NoUpdates: true})
	var rows []post
	err = client.Run(ctx, func(ctx context.Context) error {
		st, err := client.Auth().Status(ctx)
		if err != nil {
			return err
		}
		if !st.Authorized {
			return errors.New("现有 Telegram 会话未登录")
		}
		rows, err = history(ctx, client.API(), *limit)
		return err
	})
	if err != nil {
		return err
	}
	if err = save(*out, rows); err != nil {
		return err
	}
	fmt.Printf("%d records, %s to %s -> %s\n", len(rows), utc(rows[0].date), utc(rows[len(rows)-1].date), *out)
	return nil
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
