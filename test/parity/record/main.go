// Command record asks a real Zulip every question and saves its answers. Start
// it with test/parity/zulip.sh first.
//
//	go run ./test/parity/record          save the answers
//	go run ./test/parity/record -check   only say whether the saved ones still hold
//	go run ./test/parity/record -case x  only cases with x in their name
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/occupysaas/whisperwell/test/parity"
)

const answers = "test/parity/answers"

func main() {
	check := flag.Bool("check", false, "compare with the saved answers, and save nothing")
	only := flag.String("case", "", "run only the cases with this in their name")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *check, *only); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, check bool, only string) error {
	cases := slices.DeleteFunc(slices.Clone(parity.Cases), func(c parity.Case) bool { return !strings.Contains(c.ID(), only) })
	zulip, err := parity.NewZulip(ctx, "test/parity/zulip.sh", len(cases))
	if err != nil {
		return err
	}
	problems := make([]error, len(cases))
	next := make(chan int)
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			for i := range next {
				problems[i] = one(ctx, zulip, cases[i], check)
			}
		})
	}
	for i := range cases {
		next <- i
	}
	close(next)
	workers.Wait()
	failed := 0
	for i, problem := range problems {
		if problem != nil {
			failed++
			fmt.Fprintf(os.Stderr, "%s: %v\n", cases[i].ID(), problem)
		}
	}
	if only == "" {
		old, err := leftover(check)
		if err != nil {
			return err
		}
		failed += old
	}
	if failed > 0 {
		return fmt.Errorf("%d problems", failed)
	}
	fmt.Printf("%d cases\n", len(cases))
	return nil
}

func one(ctx context.Context, zulip *parity.Zulip, c parity.Case, check bool) error {
	result, err := parity.Do(ctx, zulip, c)
	if err != nil {
		return err
	}
	if !check {
		return parity.Write(answers, c, result)
	}
	saved, err := os.ReadFile(filepath.Join(answers, filepath.FromSlash(c.ID())+".json"))
	if err != nil {
		return err
	}
	now, err := parity.Encode(result)
	if err != nil {
		return err
	}
	if !bytes.Equal(saved, now) {
		return fmt.Errorf("the saved answer isn't what Zulip says now:\n%s", now)
	}
	return nil
}

// leftover finds answers without a case, and deletes them unless it only checks.
func leftover(check bool) (count int, err error) {
	err = filepath.WalkDir(answers, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		id := strings.TrimSuffix(filepath.ToSlash(strings.TrimPrefix(path, filepath.FromSlash(answers)+string(filepath.Separator))), ".json")
		if slices.ContainsFunc(parity.Cases, func(c parity.Case) bool { return c.ID() == id }) {
			return nil
		}
		if !check {
			return os.Remove(path)
		}
		count++
		fmt.Fprintf(os.Stderr, "%s has no case\n", path)
		return nil
	})
	return count, err
}
