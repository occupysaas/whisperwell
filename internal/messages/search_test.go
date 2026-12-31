package messages

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

func TestSearchLimits(t *testing.T) {
	for _, text := range []string{strings.Repeat("word ", 65), strings.Repeat("a", 129), strings.Repeat("!", 4097)} {
		raw, _ := json.Marshal(text)
		if new(narrow).addSearch(t.Context(), nil, term{operand: raw}) == nil {
			t.Fatal("accepted long search")
		}
	}
}

func TestSearchTimeout(t *testing.T) {
	db := storetest.New(t)
	ctx := t.Context()
	poolConn, err := db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer poolConn.Release()
	tx, err := poolConn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	limited, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if err = searchTimeout(limited, tx, 0); err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(limited, "SELECT pg_sleep(1)")
	if err == nil || !strings.Contains(searchError(limited, filters{{operator: "search"}}, err).Error(), "timed out") {
		t.Fatal(err)
	}
	conn := tx.Conn()
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err = conn.Ping(ctx); err != nil {
		t.Fatal(err)
	}
}
