// Command broadcast tells every signed-in device about an app update.
// It only counts devices unless -send is given.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"

	"mandalhisab/internal/jobs"
	"mandalhisab/internal/postgres"
	"mandalhisab/internal/push"
)

func main() {
	version := flag.String("version", "", "new version, for example 2.0.0")
	build := flag.Int("build", 0, "new build number")
	url := flag.String("url", "", "https download address")
	force := flag.Bool("force", false, "ask the app to insist on the update")
	title := flag.String("title", "🚩 मंडळ हिशोब - नवीन व्हर्जन उपलब्ध!", "")
	body := flag.String("body", "अ‍ॅपमध्ये नवीन सुविधा व सुधारणा आल्या आहेत. त्वरित अपडेट करा.", "")
	send := flag.Bool("send", false, "really send")
	flag.Parse()
	if *version == "" || *build < 1 || *url == "" {
		log.Fatal("-version, -build and -url are required")
	}
	raw, err := os.ReadFile(os.Getenv("FIREBASE_CREDENTIALS"))
	if err != nil {
		log.Fatal("cannot read FIREBASE_CREDENTIALS")
	}
	firebase, err := push.Parse(raw)
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	pool, err := postgres.Open(ctx, os.Getenv("MANDAL_DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	sent, failed, err := jobs.Worker{Pool: pool, Push: firebase}.Broadcast(ctx, push.Message{Title: *title, Body: *body, Data: map[string]string{
		"type": "APP_UPDATE", "latestVersion": *version, "latestBuildNumber": strconv.Itoa(*build), "forceUpdate": strconv.FormatBool(*force),
		"downloadUrl": *url, "title": *title, "body": *body}}, !*send)
	if err != nil {
		log.Fatal(err)
	}
	if !*send {
		fmt.Printf("%d devices would receive this. Add -send to send it.\n", sent)
		return
	}
	fmt.Printf("sent %d, failed %d\n", sent, failed)
}
