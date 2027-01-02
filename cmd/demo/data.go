package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/slackbot/slacktest"
	"github.com/aurimasniekis/go-spacemate/internal/spaceman/spacemantest"
)

// people are the accounts; the first is the administrator the server starts
// with.
//
//nolint:gochecknoglobals // read-only table
var people = []struct {
	username, name, role, about string
	disabled                    bool
}{
	{username: "admin", role: "admin", about: "may do everything"},
	{username: "mara", name: "Mara Lind", role: "editor", about: "reviews the tasks of Orbit"},
	{username: "tomas", name: "Tomas Berg", role: "viewer", about: "proposes tasks in Orbit and Harbor"},
	{username: "oskar", name: "Oskar Wren", role: "viewer", disabled: true},
}

// proposal is a task of the demo and how far it gets.
type proposal struct {
	title, kind, priority, text string
	labels, done                []string
	// become is the state it ends in; empty: proposed.
	become string
	// said is a comment, or the question or reason of the reviewer.
	said string
	// files come with it.
	files []attachment
	// result is what the agents write when it is done, and handed the files
	// they hand over for the requester.
	result string
	handed []handed
}

type handed struct {
	attachment
	caption string
}

//nolint:gochecknoglobals // read-only table
var proposals = []proposal{
	{title: "Remember the last used labels", kind: "improvement", priority: "low", text: "The capture sheet always starts empty. It should offer the labels I used last.", labels: []string{"capture"}, become: "done",
		result: "The capture sheet offers the last five labels.\n\n- They are kept on the device, per account\n- A label that was deleted is not offered any more\n\nInternal: the suggestions are behind the flag `capture.recent_labels`, which is on everywhere since this release.",
		handed: []handed{
			{attachment{"labels in the sheet.png", listPicture(3)}, "The capture sheet with the last labels offered"},
			{attachment{"how to try it.txt", []byte("1. Open the capture sheet.\n2. Add an item with a label.\n3. Open the sheet again: the label is offered first.\n")}, "Steps to try it on your phone"},
			{attachment{"one page summary.pdf", []byte("%PDF-1.4\n1 0 obj<</Type/Catalog>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF\n")}, ""},
		}},
	{title: "Offline changes are lost after an update", kind: "bug", priority: "urgent", text: "After the app updates itself, changes made offline are gone.\n\n1. Go offline and add an item\n2. Update the app\n3. Go online", labels: []string{"sync", "mobile"},
		done: []string{"Offline changes survive an update", "A test covers it"}, become: "in_progress",
		files: []attachment{{"after the update.png", listPicture(4)}, {"sync.log", []byte("09:14:02 offline, 3 changes waiting\n09:15:40 update installed\n09:15:44 online\n09:15:45 synced, 0 changes sent\n")}}},
	{title: "Dark icons on the home screen", kind: "improvement", priority: "normal", text: "The icon is hard to see on a dark home screen.", labels: []string{"mobile"}, become: "received"},
	{title: "Describe the webhook payloads", kind: "documentation", priority: "normal", text: "The payloads are only described in the code.", labels: []string{"docs"}, become: "accepted"},
	{title: "Rebuild the app in another framework", kind: "maintenance", priority: "low", text: "It might be faster.", become: "rejected", said: "Speed is fine today, and this would stop everything else for months."},
	{title: "Search finds nothing with umlauts", kind: "bug", priority: "high", text: "Searching for *Müller* finds nothing, *Muller* finds the item.", labels: []string{"search"}, become: "needs_information", said: "Does it happen on the web too, or only on the phone?"},
	{title: "Reminders that repeat every second week", kind: "feature", priority: "normal", text: "Reminders repeat daily, weekly or monthly. Our cleaning rota is every second week.", labels: []string{"reminders"},
		done: []string{"Any number of weeks can be chosen", "The next three dates are shown"}, become: "ready"},
	{title: "Share a list with somebody outside", kind: "feature", priority: "high", text: "A read-only link would do.\n\n- It can be switched off\n- It shows no names", labels: []string{"sharing"}, said: "A link that ends by itself after a week would be good too."},
	{title: "Why is the first sync slow?", kind: "investigation", priority: "normal", text: "The first sync takes over a minute with 5,000 items. Find out where the time goes.", labels: []string{"sync"}},
}

// fill enters the demo data. Add what your product is about here, so that
// "make demo" shows it with something in it.
func fill(ctx context.Context, w *world, url, origin, hooks string) error {
	s := site{url: url, origin: origin}
	admin := s.signIn(ctx, people[0].username)

	admin.put("/settings/general", object{"instance_name": "Demo", "timezone": ""})
	admin.put("/settings/webhooks", object{"allow_http": true, "allowed_networks": []string{"127.0.0.0/8"}})
	// Before the other data, so that its events are delivered.
	admin.post("/webhooks", object{"name": "Automation", "url": hooks + "/works", "enabled": true, "event_types": []string{}}, nil)
	admin.post("/webhooks", object{"name": "Old chat bridge", "url": hooks + "/broken", "enabled": true, "event_types": []string{"user.*"}, "max_attempts": 3}, nil)
	admin.put("/settings/spaceman", object{"url": w.manURL, "read_token": spacemantest.ReadToken, "inbox_token": spacemantest.InboxToken, "inquiry_token": spacemantest.AskToken})
	admin.patch("/settings/assistant", object{"enabled": true, "auth": "host_login"})
	admin.put("/settings/slack", object{"enabled": true, "app_token": slacktest.AppToken, "bot_token": slacktest.BotToken})

	ids := map[string]string{}
	for _, p := range people[1:] {
		var out struct{ ID string }
		admin.post("/users", object{"username": p.username, "display_name": p.name, "email": p.username + "@example.com", "roles": []string{p.role}, "disabled": p.disabled, "password": demoPassword}, &out)
		ids[p.username] = out.ID
	}
	if admin.err != nil {
		return admin.err // the others could not sign in
	}
	mara, tomas := s.signIn(ctx, "mara"), s.signIn(ctx, "tomas")

	orb := admin.space(orbit, "orbit", "Orbit", "ORB", "#7c5cff", "Personal capture and planning: tasks, notes and reminders.", "documentation")
	hbr := admin.space(harbor, "harbor", "Harbor", "HBR", "#14b8a6", "Internal deployment portal.", "board_only")
	for _, m := range [][3]string{{orb, "mara", "manager"}, {orb, "tomas", "contributor"}, {hbr, "tomas", "contributor"}, {hbr, "mara", "viewer"}} {
		admin.send(http.MethodPut, "/spaces/"+m[0]+"/members/"+ids[m[1]], "", object{"role": m[2]}, nil)
	}
	for _, p := range proposals {
		if err := tomas.propose(ctx, w, mara, orb, p); err != nil {
			return err
		}
	}
	admin.post("/spaces/"+hbr+"/tasks", object{"title": "Show who started a deployment", "description": "The list only has the time.", "type": "feature", "priority": "normal"}, nil)
	if err := cmp.Or(admin.err, mara.err, tomas.err); err != nil {
		return err
	}
	if err := talk(ctx, w, admin, mara, tomas, orb); err != nil {
		return err
	}

	admin.token("Terraform", 365, "*:*")
	admin.token("Status display", 30, "system:read")
	assistant := admin.token("Assistant", 90, "spaces:read", "tasks:read", "tasks:propose")
	admin.post("/jobs/housekeeping/run", nil, nil)
	// Otherwise it would take a minute until SpaceMan is asked what became of the tasks.
	admin.post("/jobs/follow-tasks/run", nil, nil)
	if err := cmp.Or(admin.err, mara.err, tomas.err); err != nil {
		return err
	}
	return errors.Join(
		s.assistant(ctx, assistant, toolCall{"list_spaces", object{}}, toolCall{"list_tasks", object{"space": "orbit", "limit": 5}}, toolCall{"get_task", object{"id": "ORB-99"}}),
	)
}

// space connects a space and returns its ID.
func (p *person) space(upstream, slug, name, prefix, color, about, access string) string {
	var out struct{ ID string }
	p.post("/spaces", object{"upstream_id": upstream, "slug": slug, "name": name, "task_prefix": prefix, "color": color, "description": about, "enabled": true, "participation": "channel_participants", "allow_proposals": true,
		"inquiry_access": access, "knowledge": []object{{"role": "lead", "pattern": "docs/*.md", "level": "documentation"}},
		"notifications": object{"created": true, "question": true, "approved": true, "rejected": true, "delivered": false, "completed": true}}, &out)
	return out.ID
}

type task struct {
	ID, Key, State, Delivery string
	Revision, Version        int64
	Submitted                struct {
		CorrelationID string `json:"correlation_id"`
	}
}

// propose proposes a task and lets the reviewer take it as far as it goes.
func (p *person) propose(ctx context.Context, w *world, reviewer *person, space string, t proposal) error {
	var out task
	p.post("/spaces/"+space+"/tasks", object{"title": t.title, "description": t.text, "type": t.kind, "priority": t.priority, "labels": append([]string{}, t.labels...), "acceptance_criteria": append([]string{}, t.done...), "file_ids": p.attach(t.files...)}, &out)
	return p.take(ctx, w, reviewer, out, t)
}

// take lets the reviewer take a proposed task as far as the demo wants it.
func (p *person) take(ctx context.Context, w *world, reviewer *person, out task, t proposal) error {
	seen := object{"revision": out.Revision, "version": out.Version, "comment": t.said}
	path := "/tasks/" + out.ID
	switch t.become {
	case "":
		if t.said != "" {
			reviewer.post(path+"/comments", object{"body": t.said}, nil)
		}
	case "needs_information":
		reviewer.post(path+"/question", seen, nil)
	case "rejected":
		reviewer.post(path+"/reject", seen, nil)
	case "ready":
		reviewer.post(path+"/ready", seen, nil)
	default:
		seen["priority"] = t.priority
		if t.become == "accepted" {
			// SpaceMan is busy for this one: it waits for its next try.
			w.spaceman.Fault(func(w http.ResponseWriter, _ bool) bool {
				w.Header().Set("Retry-After", "3600")
				http.Error(w, "too many requests", http.StatusTooManyRequests)
				return true
			})
			defer w.spaceman.Fault(nil)
		}
		reviewer.post(path+"/approval", seen, nil)
		if t.become == "accepted" {
			return cmp.Or(p.err, reviewer.err, eventually(ctx, "the failed delivery of "+out.Key, func() bool {
				reviewer.get(path, &out)
				return reviewer.err != nil || out.Delivery == "retrying"
			}))
		}
		if err := eventually(ctx, "the delivery of "+out.Key, func() bool {
			reviewer.get(path, &out)
			return reviewer.err != nil || out.Delivery == "delivered"
		}); err != nil {
			return cmp.Or(reviewer.err, err)
		}
		switch t.become {
		case "done":
			w.spaceman.Triage(out.Submitted.CorrelationID, "done", "", "done")
			w.spaceman.Result(out.Submitted.CorrelationID, t.result)
			for _, f := range t.handed {
				w.spaceman.Hand(out.Submitted.CorrelationID, f.name, string(f.content), f.caption)
			}
		case "in_progress":
			w.spaceman.Triage(out.Submitted.CorrelationID, "done", "", "running")
		}
	}
	return cmp.Or(p.err, reviewer.err)
}

// talk has conversations on the web and one in a Slack channel.
func talk(ctx context.Context, w *world, admin, mara, tomas *person, orb string) error {
	// Two questions to the project's space: one with its answer, and one that
	// still waits. Before the other conversation, which stays the newest.
	var answered, waiting struct{ ID string }
	tomas.post("/conversations", object{"space_id": orb, "text": "Ask the space how long offline changes are kept."}, &answered)
	if err := cmp.Or(tomas.err, eventually(ctx, "the question to the space", func() bool { return len(w.spaceman.Inquiries()) == 1 })); err != nil {
		return err
	}
	w.spaceman.Answer(w.spaceman.Inquiries()[0].ID, "Changes made offline are **kept on the phone** until they are sent. They are not removed by age.",
		spacemantest.Evidence{Kind: "file", Reference: "docs/sync.md:12-18", Revision: "4f2c9a1"})
	if err := eventually(ctx, "the answer of the space", func() bool {
		var c struct{ Messages []struct{ From string } }
		tomas.get("/conversations/"+answered.ID, &c)
		return tomas.err != nil || len(c.Messages) > 0 && c.Messages[len(c.Messages)-1].From != ""
	}); err != nil {
		return cmp.Or(tomas.err, err)
	}
	tomas.post("/conversations", object{"space_id": orb, "text": "Ask the space whether we can schedule an export."}, &waiting)
	if err := cmp.Or(tomas.err, tomas.answered(ctx, waiting.ID)); err != nil {
		return err
	}

	// A task asked for in the web chat, done, with files to release into it.
	// Finished before the next conversation, so that its notices do not make this
	// the newest.
	var printed struct{ ID string }
	tomas.post("/conversations", object{"space_id": orb, "text": "Please propose a task: I want to print a list."}, &printed)
	if err := cmp.Or(tomas.err, tomas.answered(ctx, printed.ID)); err != nil {
		return err
	}
	var found struct{ Items []task }
	mara.get("/tasks?q=Print+a+list", &found)
	if mara.err != nil || len(found.Items) != 1 {
		return cmp.Or(mara.err, errors.New("the task of the web chat was not proposed"))
	}
	var print task
	mara.get("/tasks/"+found.Items[0].ID, &print)
	if err := tomas.take(ctx, w, mara, print, proposal{become: "done", priority: "normal", result: "A list can be printed from its menu.", handed: []handed{
		{attachment{"printed list.png", listPicture(5)}, "A list as it comes out of the printer"},
		{attachment{"how to print.txt", []byte("1. Open the list.\n2. Choose Print in its menu.\n")}, "Steps to print one"},
	}}); err != nil {
		return err
	}
	admin.post("/jobs/follow-tasks/run", nil, nil)
	if err := eventually(ctx, "the files of the task of the web chat", func() bool {
		var got struct {
			State  string
			Handed []struct{ State string } `json:"handed_files"`
		}
		mara.get("/tasks/"+print.ID, &got)
		return mara.err != nil || got.State == "done" && len(got.Handed) == 2 && got.Handed[0].State == "stored" && got.Handed[1].State == "stored"
	}); err != nil {
		return cmp.Or(mara.err, err)
	}

	var chat struct{ ID string }
	tomas.post("/conversations", object{"space_id": orb, "text": "Can I export my items as CSV?",
		"file_ids": tomas.attach(attachment{"my list.png", listPicture(6)}, attachment{"wanted.csv", []byte("title;labels;due\nWater the plants;home;2026-03-01\nBook the train;travel, work;2026-03-04\n")})}, &chat)
	if err := tomas.answered(ctx, chat.ID); err != nil {
		return err
	}

	if err := eventually(ctx, "the connection to Slack", w.slack.Connected); err != nil {
		return err
	}
	for name, space := range map[string]string{"C0ORBIT": orb, "C0RANDOM": ""} {
		admin.post("/channels", object{"platform": "slack", "installation": slacktest.Team, "channel_id": name, "name": map[string]string{"C0ORBIT": "#orbit-dev", "C0RANDOM": "#random"}[name], "space_id": space, "enabled": space != "",
			"allow_proposals": true, "allow_foreign": false, "reply_triggers": false, "notify": true, "inquiry_access": "documentation"}, nil)
	}
	if admin.err != nil {
		return admin.err
	}
	w.slack.Person("U0PETRA", "Petra Novak", false)
	w.slack.Person("U0JONAS", "Jonas Weiss", false)
	at := time.Now().Add(-20 * time.Minute)
	ts := func(minute int) string {
		return fmt.Sprintf("%d.000100", at.Add(time.Duration(minute)*time.Minute).Unix())
	}
	first := ts(0)
	w.slack.Say("C0ORBIT", slacktest.Msg{User: "U0PETRA", TS: first, Text: "The finance team asks for their items in a spreadsheet again."})
	w.slack.Say("C0ORBIT", slacktest.Msg{User: "U0JONAS", TS: ts(2), Thread: first, Text: "We only have JSON. One row for each item would be enough for them, with the labels in one column."})
	w.slack.Say("C0ORBIT", slacktest.Msg{User: "U0PETRA", TS: ts(5), Thread: first, Text: "Careful with the separator, they use a comma as decimal sign."})
	if !w.slack.Mention("C0ORBIT", slacktest.Msg{User: "U0JONAS", TS: ts(8), Thread: first, Text: "<@" + slacktest.Bot + "> please propose a task for the CSV export"}) {
		return errors.New("the mention in Slack was not taken")
	}
	return eventually(ctx, "the answer in Slack", func() bool { return len(w.slack.Posts()) > 0 })
}

// answered waits until nothing is being answered in a conversation.
func (p *person) answered(ctx context.Context, id string) error {
	err := eventually(ctx, "the answer", func() bool {
		var c struct{ Working bool }
		p.get("/conversations/"+id, &c)
		return p.err != nil || !c.Working
	})
	return cmp.Or(p.err, err)
}
