// Command admission joins one SurgeFront queue and polls until the session is admitted.
// It does not print the admission token.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	surgefront "github.com/zaheercena/surgefront/sdk/go"
)

func main() {
	base := os.Getenv("SURGEFRONT_BASE_URL")
	key := os.Getenv("SURGEFRONT_API_KEY")
	host := os.Getenv("SURGEFRONT_HOST")
	path := os.Getenv("SURGEFRONT_PATH")
	if path == "" {
		path = "/generate"
	}
	client, err := surgefront.New(base, key)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	joined, err := client.Join(ctx, surgefront.JoinRequest{Host: host, Path: path, Method: "POST"})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if joined.Decision == "admitted" || joined.Decision == "bypass" || joined.Decision == "fail_open" {
		fmt.Printf("%s\n", joined.Decision)
		return
	}
	if joined.Decision != "queued" {
		fmt.Fprintf(os.Stderr, "decision %s\n", joined.Decision)
		os.Exit(1)
	}
	fmt.Printf("queued position %d\n", joined.Position)
	for {
		status, err := client.QueueStatus(ctx, joined.PolicyID, joined.SessionID)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if status.State == "admitted" || status.Decision == "admitted" {
			fmt.Println("admitted")
			return
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			fmt.Fprintln(os.Stderr, ctx.Err())
			os.Exit(1)
		case <-timer.C:
		}
	}
}
