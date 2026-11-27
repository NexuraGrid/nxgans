package modules_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// timedUp is how a compose up runs on the host: bounded by the stack timeout
// (10 minutes by default).
func timedUp(cmd string, secs int, shown string) string {
	n := strconv.Itoa(secs)
	return "nxg_start=$(date +%s); timeout -k 30 " + n + " sh -c " + shq(cmd) + "; nxg_rc=$?; " +
		"if [ $nxg_rc -ne 0 ] && [ $(( $(date +%s) - nxg_start )) -ge " + n + " ]; then " +
		"echo 'compose up did not finish within " + shown + " and was stopped (set timeout: on this compose entry to wait longer)' >&2; fi; exit $nxg_rc"
}

func up10(cmd string) string { return timedUp(cmd, 600, "10m") }

func TestComposeUpIsBoundedByTenMinutesByDefault(t *testing.T) {
	fake := porttest.NewFake().On(readShopSpec, ports.Output{ExitCode: 3})

	changes, err := shop.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || changes[0].Commands[0] != up10(shopCompose+" up -d --remove-orphans") {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestComposeUpUsesTheTimeoutOfTheStack(t *testing.T) {
	s := shop
	s.Timeout = 45 * time.Minute
	fake := porttest.NewFake().On(readShopSpec, ports.Output{ExitCode: 3})

	changes, err := s.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || changes[0].Commands[0] != timedUp(shopCompose+" up -d --remove-orphans", 2700, "45m") {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestComposeTimeoutDoesNotChangeTheStackSpec(t *testing.T) {
	s := shop
	s.Timeout = 45 * time.Minute
	if s.SpecHash() != shop.SpecHash() {
		t.Fatal("changing the timeout would recreate the stack")
	}
}

func TestComposeNegativeTimeoutIsRefused(t *testing.T) {
	s := shop
	s.Timeout = -time.Minute
	if _, err := s.Plan(context.Background(), porttest.NewFake()); err == nil || !strings.Contains(err.Error(), "compose[shop]: timeout must be more than 0") {
		t.Fatalf("err = %v", err)
	}
}
