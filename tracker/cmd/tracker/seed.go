package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// seedSample builds the invented "Checkout" project from the design brief.
// Every name and issue in it is made up. It is for development only, and
// refuses to run twice.
func seedSample(ctx context.Context) error {
	store, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	svc := app.New(store, nil)

	ana := domain.Identity{Subject: "dev:ana", Name: "Ana R."}
	m, err := svc.CreateWorkspace(ctx, ana, app.NewWorkspace{Name: "Sample team", Slug: "sample-team"})
	var de *domain.Error
	if errors.As(err, &de) && de.Kind == domain.Conflict {
		// Running it again is not a mistake: there is nothing left to add.
		fmt.Println("the sample workspace already exists; nothing was added")
		return nil
	}
	if err != nil {
		return err
	}
	a := app.Actor{Subject: ana.Subject, Workspace: m.Workspace, Member: m.Member}
	people := map[string]string{"Ana R.": m.Member.ID}
	for _, p := range []struct {
		name, subject string
		role          domain.Role
	}{{"Marcus T.", "dev:marcus", domain.RoleApprover}, {"Priya N.", "dev:priya", domain.RoleMember}} {
		pm, _, err := svc.AddMember(ctx, a, app.NewMember{Kind: domain.Person, Name: p.name, Subject: p.subject, Role: p.role, AllProjects: true})
		if err != nil {
			return err
		}
		people[p.name] = pm.ID
	}
	// Two invented agents. They do nothing until an MCP server is run for
	// them; see the README's "Run it with an agent".
	for _, g := range []struct{ name, subject string }{{"builder-1", "dev:builder-1"}, {"planner", "dev:planner"}} {
		if _, _, err := svc.AddMember(ctx, a, app.NewMember{Kind: domain.Agent, Name: g.name, Subject: g.subject, AllProjects: true}); err != nil {
			return err
		}
	}
	if _, err := svc.CreateProject(ctx, a, "CHK", "Checkout"); err != nil {
		return err
	}

	type row struct {
		title, desc string
		status      domain.Status
		prio        domain.Priority
		holder      string
		criteria    []string
		blockedBy   string // title of the issue it waits on
	}
	rows := []row{
		{title: "Rotate the payment provider keys", desc: "The live keys are a year old. Issue new ones, switch over, and revoke the old pair.", status: domain.InProgress, prio: domain.High, holder: "Priya N."},
		{title: "Upgrade the payments SDK", desc: "Version 4 is required by March. It needs the new keys first.", status: domain.InProgress, prio: domain.Medium, holder: "Marcus T.", blockedBy: "Rotate the payment provider keys"},
		{title: "Split the payment form into steps", desc: "Customers abandon the form on phones. Show address, delivery and payment one at a time, and keep what they typed when they go back.",
			status: domain.Ready, prio: domain.High, criteria: []string{"Each step works with a keyboard and a screen reader", "Going back keeps every field", "The existing payment tests still pass"}},
		{title: "Retry failed webhooks with backoff", desc: "A failed webhook is retried once and then dropped. Retry five times, waiting longer each time, and record the final failure.", status: domain.Ready, prio: domain.High},
		{title: "Show tax before the final step", desc: "Customers see tax only on the last screen. Show it as soon as the address is known.", status: domain.Ready, prio: domain.Medium, holder: "Ana R."},
		{title: "Move receipts to the new email template", desc: "Receipts still use the old layout. Move them to the shared template and keep the line items.", status: domain.Ready, prio: domain.Medium, holder: "Priya N."},
		{title: "Let customers change the delivery note after ordering", desc: "The note locks when the order is placed. Keep it editable until the parcel ships.", status: domain.Ready, prio: domain.Low},
		{title: "Rewrite the declined card messages", desc: "“Payment failed” tells customers nothing. Say what happened and what to try next.", status: domain.InProgress, prio: domain.Low, holder: "Ana R."},
		{title: "Keep the cart when a session expires", desc: "Signing in again empties the cart. Keep its contents across the new session.", status: domain.InReview, prio: domain.Medium, holder: "Marcus T."},
		{title: "Offer a gift receipt", status: domain.Backlog, prio: domain.Low},
		{title: "Warn before a saved card expires", status: domain.Backlog, prio: domain.Medium},
		{title: "Sort saved addresses by last used", status: domain.Backlog, prio: domain.Low},
		{title: "Support Apple Pay on the web", status: domain.Backlog, prio: domain.Medium},
		{title: "Show progress while the card is checked", status: domain.Done, prio: domain.Medium, holder: "Marcus T."},
		{title: "Keep the order summary visible on small screens", status: domain.Done, prio: domain.Low, holder: "Ana R."},
		{title: "Remove the unused coupon field", status: domain.Done, prio: domain.Low, holder: "Priya N."},
	}
	keys := map[string]string{}
	for _, r := range rows {
		in := app.NewIssue{Title: r.title, Description: r.desc, Status: r.status, Priority: r.prio, AssigneeID: people[r.holder]}
		for _, c := range r.criteria {
			in.Criteria = append(in.Criteria, domain.Criterion{Text: c})
		}
		v, err := svc.CreateIssue(ctx, a, "CHK", in)
		if err != nil {
			return err
		}
		keys[r.title] = v.Issue.Key()
		if r.blockedBy != "" {
			if _, err := svc.AddBlocker(ctx, a, v.Issue.Key(), keys[r.blockedBy]); err != nil {
				return err
			}
		}
	}
	fmt.Printf("created the sample workspace %q with %d issues. Sign in as ana, marcus or priya.\n", m.Workspace.Slug, len(rows))
	return nil
}
