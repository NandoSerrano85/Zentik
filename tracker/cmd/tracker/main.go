// Command tracker is the Zentik tracker API: issues, history and imports
// for the web app, stored in PostgreSQL.
package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/github"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/httpapi"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/identity"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/jiracsv"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/passkeys"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/postgres"
	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

const usage = `Usage: tracker <command>

  migrate      Apply database migrations. Connects as the role that owns the schema.
  prepare      Run before the tracker is deployed, as the role that owns the schema:
               migrate, then make sure the login serve connects with (zentik_login)
               exists, has the password given, and has no rights of its own.
  serve        Serve the API.
  new-workspace
               Make a workspace for somebody, and print the link they join by. They
               are its owner. This is how the first person gets in (passkey).
  owner-link   Print a new link for an owner who has lost their passkey and has no
               other owner to ask. The old passkey stops working (passkey).
  add-member   Add a person or an agent to a workspace, with what they may do and open.
  set-access   Change what somebody may do and open, end their access or give it back.
  gate-report  Say what a workspace's history shows for the phase 3 gate: the issues
               agents took from Ready to Done, and any change by an agent that
               needed an approver and has none. Exits 1 if there is such a change.
  link-repository
               Name the GitHub repository whose pull requests count for a project,
               and print the address GitHub must deliver to.
  webhook-secret
               Print the secret GitHub must sign a workspace's deliveries with, and
               nothing else. Each workspace has its own.
  hash-secret  Read the MCP server's secret on standard input and print its SHA-256.
  seed-sample  Create the invented "Checkout" sample workspace, for development.

Settings come from the environment:

  ZENTIK_DATABASE_URL          PostgreSQL address (all commands)
  ZENTIK_MIGRATE_DATABASE_URL  Address for migrate, if it differs from the one above
  ZENTIK_LOGIN_PASSWORD        The password prepare gives zentik_login: letters and
                               digits, 32 or more. serve then connects as zentik_login
                               with it, in ZENTIK_DATABASE_URL
  ZENTIK_LISTEN_ADDR           Where serve listens (default 127.0.0.1:8080)
  ZENTIK_AUTH                  "passkey", "oidc" or "dev" (serve; the commands that make
                               links read it too)
  ZENTIK_PUBLIC_URL            The address people open Zentik at, as a browser shows it
                               (passkey). Passkeys are tied to it: after a change of
                               address everybody needs a new link
  ZENTIK_OIDC_ISSUER           The provider's issuer address (oidc)
  ZENTIK_OIDC_AUDIENCE         The audience tokens must carry (oidc)
  ZENTIK_OIDC_CLIENT_ID        The web app's client ID; only its tokens are taken (oidc)
  ZENTIK_DEV_AUTH_SECRET       Secret shared with the web app, 32 characters or more (dev)
  ZENTIK_MCP_TOKEN_SHA256      SHA-256 of the secret the MCP server presents, as 64 hex
                               digits (serve). Make it with "tracker hash-secret". Without
                               it the routes for agents refuse everyone.
  ZENTIK_GITHUB_WEBHOOK_SECRET_FILE
                               A file holding this server's secret for GitHub, 32 characters
                               or more (serve, webhook-secret). Each workspace's webhook
                               secret is derived from it; GitHub is never given this one.
                               Without it the address for GitHub refuses everyone.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch os.Args[1] {
	case "migrate":
		err = migrate(ctx)
	case "prepare":
		err = prepare(ctx, os.Stdout)
	case "serve":
		err = serve(ctx)
	case "gate-report":
		err = gateReport(ctx, os.Args[2:])
	case "link-repository":
		err = linkRepository(ctx, os.Args[2:])
	case "webhook-secret":
		err = webhookSecret(ctx, os.Args[2:])
	case "new-workspace":
		err = newWorkspace(ctx, os.Args[2:], os.Stdout)
	case "owner-link":
		err = ownerLink(ctx, os.Args[2:], os.Stdout)
	case "add-member":
		err = addMember(ctx, os.Args[2:])
	case "set-access":
		err = setAccess(ctx, os.Args[2:])
	case "seed-sample":
		err = seedSample(ctx)
	case "hash-secret":
		err = hashSecret(os.Stdin, os.Stdout)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tracker:", err)
		os.Exit(1)
	}
}

func databaseURL() (string, error) {
	u := os.Getenv("ZENTIK_DATABASE_URL")
	if u == "" {
		return "", errors.New("set ZENTIK_DATABASE_URL to the PostgreSQL address")
	}
	return u, nil
}

func migrate(ctx context.Context) error {
	u := os.Getenv("ZENTIK_MIGRATE_DATABASE_URL")
	if u == "" {
		var err error
		if u, err = databaseURL(); err != nil {
			return err
		}
	}
	applied, err := postgres.Migrate(ctx, u, func(said string) { fmt.Println(said) })
	for _, name := range applied {
		fmt.Println("applied", name)
	}
	if err == nil && len(applied) == 0 {
		fmt.Println("nothing to apply")
	}
	return err
}

// prepare is everything a deployment does as the database's owner, in one
// command, so that the owner's address is given to this and to nothing
// that serves. It takes that address under its own name only: the address
// serve uses must never be the owner's.
func prepare(ctx context.Context, out io.Writer) error {
	u := os.Getenv("ZENTIK_MIGRATE_DATABASE_URL")
	if u == "" {
		return errors.New("set ZENTIK_MIGRATE_DATABASE_URL to the address of the role that owns the schema")
	}
	password := os.Getenv("ZENTIK_LOGIN_PASSWORD")
	if password == "" {
		return errors.New("set ZENTIK_LOGIN_PASSWORD to the password for the login serve connects with")
	}
	// Before anything is changed: a password that will be refused should
	// not leave a migrated database and no login.
	if err := postgres.CheckLoginPassword(password); err != nil {
		return fmt.Errorf("ZENTIK_LOGIN_PASSWORD: %w", err)
	}
	applied, err := postgres.Migrate(ctx, u, func(said string) { fmt.Fprintln(out, said) })
	for _, name := range applied {
		fmt.Fprintln(out, "applied", name)
	}
	if err != nil {
		return err
	}
	if err := postgres.EnsureLogin(ctx, u, password); err != nil {
		return err
	}
	fmt.Fprintf(out, "the login %s is ready\n", postgres.ServeLogin)
	return nil
}

func openStore(ctx context.Context) (*postgres.Store, error) {
	u, err := databaseURL()
	if err != nil {
		return nil, err
	}
	return postgres.Open(ctx, u)
}

// newService is the tracker on a store, with passkeys when ZENTIK_AUTH says
// so. refused is told why a passkey was not taken; it may be nil.
func newService(store *postgres.Store, getenv func(string) string, refused func(string)) (*app.Service, error) {
	svc := app.New(store, nil)
	if getenv("ZENTIK_AUTH") != "passkey" {
		return svc, nil
	}
	p, err := passkeys.New(getenv("ZENTIK_PUBLIC_URL"))
	if err != nil {
		return nil, err
	}
	p.Refused = refused
	return svc.WithPasskeys(p), nil
}

// oneSignIn refuses settings for two ways to sign in at once: which of them
// counts must not be a guess.
func oneSignIn(auth string, environ []string) error {
	if auth != "passkey" {
		return nil
	}
	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		if value != "" && (strings.HasPrefix(name, "ZENTIK_OIDC_") || name == "ZENTIK_DEV_AUTH_SECRET") {
			return fmt.Errorf("ZENTIK_AUTH=passkey and %s are both set. Choose one way to sign in, and take the other's settings away", name)
		}
	}
	return nil
}

func verifier(ctx context.Context, svc *app.Service) (ports.IdentityVerifier, error) {
	switch mode := os.Getenv("ZENTIK_AUTH"); mode {
	case "passkey":
		return svc, nil
	case "oidc":
		return identity.NewOIDC(ctx, os.Getenv("ZENTIK_OIDC_ISSUER"), os.Getenv("ZENTIK_OIDC_AUDIENCE"), os.Getenv("ZENTIK_OIDC_CLIENT_ID"))
	case "dev":
		return devVerifier(os.Getenv("ZENTIK_DEV_AUTH_SECRET"))
	default:
		return nil, errors.New(`set ZENTIK_AUTH to "passkey" or "oidc", or to "dev" on a development machine`)
	}
}

// checkLogin decides whether the server may run on this database login. A
// login that can do anything beyond switching to the server's role is
// refused, except with dev sign-in, where it is only reported. What counts
// is one rule, the one prepare sets a login up by: postgres.LoginRole.
func checkLogin(auth string, login postgres.LoginRole) (warning string, err error) {
	why := login.Privileged()
	if why == "" {
		return "", nil
	}
	if auth != "dev" {
		return "", fmt.Errorf(`%s. Serve with a login that has no rights of its own: see tracker/README.md, "The database login"`, why)
	}
	return why, nil
}

// ownersSettings refuses to serve while holding what only prepare may
// hold: the address of the database's owner, or the password prepare gives
// the login. With either, a serving tracker could do as the owner. Dev
// sign-in, on one machine, is let off: there migrate and serve share a
// shell.
func ownersSettings(auth string, getenv func(string) string) error {
	if auth == "dev" {
		return nil
	}
	for _, name := range []string{"ZENTIK_MIGRATE_DATABASE_URL", "ZENTIK_LOGIN_PASSWORD"} {
		if getenv(name) != "" {
			return fmt.Errorf("%s is set, and it is for prepare alone. A tracker that serves must not hold it: take it out of this service's settings", name)
		}
	}
	return nil
}

// waitForSchema returns once the database has had every migration this
// program was built with, so that nothing is served on an older one. It
// asks every so often and gives up after the limit: waiting is for a
// prepare that is on its way, not for one nobody started.
func waitForSchema(ctx context.Context, missing func(context.Context) (string, error), limit, every time.Duration, waiting func(name string)) error {
	deadline := time.Now().Add(limit)
	for said := false; ; {
		name, err := missing(ctx)
		if err != nil {
			return err
		}
		if name == "" {
			return nil
		}
		if !said {
			waiting(name)
			said = true
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the database has not had the migration %s, and this tracker does not serve without it. Run tracker prepare, or tracker migrate on a development machine", name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(every):
		}
	}
}

// loopback reports whether a listen address can be reached from this
// machine only. An address with no host listens on every interface.
func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func serve(ctx context.Context) error {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := ownersSettings(os.Getenv("ZENTIK_AUTH"), os.Getenv); err != nil {
		return err
	}
	if err := oneSignIn(os.Getenv("ZENTIK_AUTH"), os.Environ()); err != nil {
		return err
	}
	// Why a sign-in was refused goes to the log, never to the caller: a fixed
	// sentence, at most once a minute for each.
	why := identity.OnceAMinute(func(why string) { log.Warn("a sign-in was refused", "why", why) }, time.Now)
	store, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	svc, err := newService(store, os.Getenv, why)
	if err != nil {
		return err
	}
	v, err := verifier(ctx, svc)
	if err != nil {
		return err
	}
	if o, ok := v.(*identity.OIDC); ok {
		o.Refused = why
	}

	// Every connection already runs as the unprivileged role. Outside
	// development, the login behind it must be unprivileged too.
	login, err := store.LoginRole(ctx)
	if err != nil {
		return err
	}
	warning, err := checkLogin(os.Getenv("ZENTIK_AUTH"), login)
	if err != nil {
		return err
	}
	if warning != "" {
		log.Warn("the database login is privileged; this is accepted with dev sign-in only", "why", warning)
	}

	// Prepare may still be running, beside this server or not yet started.
	if err := waitForSchema(ctx, store.MissingMigration, time.Minute, time.Second, func(name string) {
		log.Warn("waiting for the database: prepare has not applied a migration this tracker needs", "migration", name)
	}); err != nil {
		return err
	}

	addr := os.Getenv("ZENTIK_LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	if os.Getenv("ZENTIK_AUTH") == "dev" {
		// Dev sign-in proves nothing about who is calling, so it is served
		// to this machine only. There is no setting that lifts this.
		if !loopback(addr) {
			return fmt.Errorf(`ZENTIK_AUTH=dev serves this machine only, and ZENTIK_LISTEN_ADDR is %q. Listen on 127.0.0.1, or use ZENTIK_AUTH=passkey`, addr)
		}
		log.Warn("dev sign-in is on: anyone holding the shared secret can act as anyone. Never use it outside development.")
	}
	mcpHash, err := mcpTokenHash(os.Getenv("ZENTIK_MCP_TOKEN_SHA256"))
	if err != nil {
		return err
	}
	if mcpHash == nil {
		log.Info("ZENTIK_MCP_TOKEN_SHA256 is not set: the routes for agents refuse everyone")
	}
	githubSecret, err := githubSecret(os.Getenv("ZENTIK_GITHUB_WEBHOOK_SECRET_FILE"))
	if err != nil {
		return err
	}
	if githubSecret == nil {
		log.Info("ZENTIK_GITHUB_WEBHOOK_SECRET_FILE is not set: the address for GitHub refuses everyone")
	}
	api := &httpapi.Server{Service: svc, Verifier: v, Log: log, ParseJiraCSV: jiracsv.Parse, Ready: store.Ping, MCPTokenHash: mcpHash, GitHubSecret: githubSecret}
	srv := &http.Server{
		Addr:              addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Info("listening", "addr", addr)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// addMember adds a person or an agent, as the People page does for people.
// It acts as an owner of the workspace, named by --as.
func addMember(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("add-member", flag.ContinueOnError)
	workspace := fs.String("workspace", "", "the workspace's address, such as checkout-team")
	as := fs.String("as", "", asHelp)
	name := fs.String("name", "", "the new member's name")
	kind := fs.String("kind", "person", "person or agent")
	subject := fs.String("subject", "", "the new member's sign-in subject (optional for a person)")
	role := fs.String("role", "", "for a person: viewer, member, approver or owner")
	projects := fs.String("projects", "", projectsHelp)
	if err := parse(fs, args); err != nil {
		return err
	}
	if *workspace == "" || *as == "" || *name == "" || *projects == "" {
		return errors.New("give --workspace, --as, --name and --projects")
	}
	if *kind == string(domain.Person) && *role == "" {
		return errors.New("give --role: viewer, member, approver or owner")
	}
	store, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	svc, err := newService(store, os.Getenv, nil)
	if err != nil {
		return err
	}
	actor, err := actingAs(ctx, svc, *as, *workspace)
	if err != nil {
		return err
	}
	in := app.NewMember{Kind: domain.MemberKind(*kind), Name: *name, Subject: *subject, Role: domain.Role(*role)}
	in.AllProjects, in.Projects = projectList(*projects)
	m, link, err := svc.AddMember(ctx, actor, in)
	if err != nil {
		return err
	}
	fmt.Printf("added %s %s to %s: %s\n", m.Kind, m.Name, actor.Workspace.Slug, access(m))
	if link != nil {
		printLink(os.Stdout, m.Name, *link)
	}
	return nil
}

const asHelp = "an owner of the workspace: their sign-in subject, or with passkeys their name"

// actingAs is the owner a command is given in the name of. Nobody can be
// asked to type the identifier of a passkey, so there a name will do.
func actingAs(ctx context.Context, svc *app.Service, as, workspace string) (app.Actor, error) {
	actor, err := svc.ActorNamed(ctx, as, workspace)
	if err != nil && svc.Passkeys() {
		return svc.OwnerNamed(ctx, workspace, as)
	}
	return actor, err
}

func printLink(out io.Writer, name string, l app.NewLink) {
	fmt.Fprintf(out, "Send this link to %s. It works once, until %s, and is shown only now:\n%s\n", name, l.ExpiresAt.UTC().Format("2 January 2006 15:04 UTC"), l.Address)
}

func passkeyService(ctx context.Context) (*app.Service, func(), error) {
	if os.Getenv("ZENTIK_AUTH") != "passkey" {
		return nil, nil, errors.New("this command is for signing in with passkeys: set ZENTIK_AUTH=passkey and ZENTIK_PUBLIC_URL, as they are for serve")
	}
	store, err := openStore(ctx)
	if err != nil {
		return nil, nil, err
	}
	svc, err := newService(store, os.Getenv, nil)
	if err != nil {
		store.Close()
		return nil, nil, err
	}
	return svc, store.Close, nil
}

// newWorkspace is how the first person gets in, and every workspace's first
// person after them: registration is closed, so an operator makes it.
func newWorkspace(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("new-workspace", flag.ContinueOnError)
	name := fs.String("name", "", "the workspace's name, such as \"Checkout team\"")
	owner := fs.String("owner", "", "the name of the person who will own it")
	slug := fs.String("workspace", "", "its address, such as checkout-team (made from the name when left out)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *name == "" || *owner == "" {
		return errors.New("give --name and --owner")
	}
	svc, done, err := passkeyService(ctx)
	if err != nil {
		return err
	}
	defer done()
	m, link, err := svc.StartWorkspace(ctx, app.NewWorkspace{Name: *name, Slug: *slug, MemberName: *owner})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "made the workspace %s, owned by %s\n", m.Workspace.Slug, m.Member.Name)
	printLink(out, m.Member.Name, link)
	return nil
}

// ownerLink lets an owner back in when nobody in the workspace can. History
// shows that the link was not another owner's doing.
func ownerLink(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("owner-link", flag.ContinueOnError)
	workspace := fs.String("workspace", "", "the workspace's address, such as checkout-team")
	name := fs.String("owner", "", "the owner's name there")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *workspace == "" || *name == "" {
		return errors.New("give --workspace and --owner")
	}
	svc, done, err := passkeyService(ctx)
	if err != nil {
		return err
	}
	defer done()
	m, link, err := svc.RestoreOwner(ctx, *workspace, *name)
	if err != nil {
		return err
	}
	printLink(out, m.Name, link)
	return nil
}

const projectsHelp = "the keys of the projects they can open, such as CHK,PAY, or all"

// parse reads a command's options and refuses anything left over: a value
// with a space in it and no quotes would otherwise be cut short in silence.
func parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%q belongs to no option; put quotes around a value that has a space in it", fs.Arg(0))
	}
	return nil
}

func projectList(s string) (all bool, keys []string) {
	if strings.EqualFold(strings.TrimSpace(s), "all") {
		return true, nil
	}
	return false, strings.Split(s, ",")
}

func access(m domain.Member) string {
	what := string(m.Role)
	if m.Kind == domain.Agent {
		what = "an agent"
	}
	if m.EndedAt != nil {
		return "access ended"
	}
	if m.AllProjects {
		return what + ", opens every project"
	}
	return what + ", opens " + strings.Join(m.Projects, ", ")
}

// setAccess changes what a member may do and open. For people the People
// page does the same.
func setAccess(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("set-access", flag.ContinueOnError)
	workspace := fs.String("workspace", "", "the workspace's address, such as checkout-team")
	as := fs.String("as", "", asHelp)
	name := fs.String("name", "", "the name of the person or agent to change")
	role := fs.String("role", "", "for a person: viewer, member, approver or owner")
	projects := fs.String("projects", "", projectsHelp)
	end := fs.Bool("end", false, "end their access; their name stays in history")
	restore := fs.Bool("restore", false, "give back access that was ended, as it was")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *workspace == "" || *as == "" || *name == "" {
		return errors.New("give --workspace, --as and --name")
	}
	var c app.AccessChange
	switch {
	case *end && *restore, (*end || *restore) && (*role != "" || *projects != ""):
		return errors.New("give --end or --restore alone, or --role and --projects")
	case *end || *restore:
		c.Ended = end
	case *role == "" && *projects == "":
		return errors.New("give --role, --projects, --end or --restore")
	}
	if *role != "" {
		c.Role = (*domain.Role)(role)
	}
	if *projects != "" {
		all, keys := projectList(*projects)
		c.AllProjects, c.Projects = &all, keys
	}
	store, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	svc, err := newService(store, os.Getenv, nil)
	if err != nil {
		return err
	}
	actor, err := actingAs(ctx, svc, *as, *workspace)
	if err != nil {
		return err
	}
	people, err := svc.People(ctx, actor)
	if err != nil {
		return err
	}
	for _, p := range people {
		if strings.EqualFold(p.Name, *name) {
			m, err := svc.ChangeAccess(ctx, actor, p.ID, p.Version, c)
			if err != nil {
				return err
			}
			fmt.Printf("%s in %s: %s\n", m.Name, actor.Workspace.Slug, access(m))
			return nil
		}
	}
	return fmt.Errorf("nobody in %s is called %q", actor.Workspace.Slug, *name)
}

// githubSecret reads the secret GitHub signs with from a file, so that it is
// in no environment listing and no process list. No setting means no
// secret, and the address for GitHub refuses everyone. A file that cannot
// be read, a file that other accounts on the machine can read, or a secret
// too short to trust, stops the server: a mistake here must not quietly
// leave that address open or shut. Every workspace's secret is derived from
// this one, so whoever reads the file can sign for all of them.
func githubSecret(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("ZENTIK_GITHUB_WEBHOOK_SECRET_FILE: the file could not be read: %w", errors.Unwrap(err))
	}
	defer f.Close()
	// The file that was opened is the one checked, not whatever the path
	// names a moment later.
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("ZENTIK_GITHUB_WEBHOOK_SECRET_FILE: the file could not be read: %w", errors.Unwrap(err))
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("ZENTIK_GITHUB_WEBHOOK_SECRET_FILE: this is not a file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("ZENTIK_GITHUB_WEBHOOK_SECRET_FILE: the file can be read by other accounts on this machine (its mode is %04o); run: chmod 600 on it", info.Mode().Perm())
	}
	raw, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return nil, fmt.Errorf("ZENTIK_GITHUB_WEBHOOK_SECRET_FILE: the file could not be read: %w", errors.Unwrap(err))
	}
	secret := []byte(strings.TrimRight(string(raw), "\r\n"))
	if len(secret) < github.MinSecret {
		return nil, fmt.Errorf("ZENTIK_GITHUB_WEBHOOK_SECRET_FILE: the secret must be at least %d characters; make one with: openssl rand -hex 32", github.MinSecret)
	}
	return secret, nil
}

// linkRepository names the repository whose pull requests count for a
// project, until there is a screen for it. It acts as an owner,
// named by --as, and prints the address to give GitHub.
func linkRepository(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("link-repository", flag.ContinueOnError)
	workspace := fs.String("workspace", "", "the workspace's address, such as checkout-team")
	as := fs.String("as", "", asHelp)
	project := fs.String("project", "", "the project's key, such as CHK")
	repository := fs.String("repository", "", "the repository as owner/name; leave empty to unlink")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *workspace == "" || *as == "" || *project == "" {
		return errors.New("give --workspace, --as and --project")
	}
	store, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	svc, err := newService(store, os.Getenv, nil)
	if err != nil {
		return err
	}
	actor, err := actingAs(ctx, svc, *as, *workspace)
	if err != nil {
		return err
	}
	p, err := svc.LinkRepository(ctx, actor, strings.ToUpper(*project), *repository)
	if err != nil {
		return err
	}
	if p.Repository == "" {
		fmt.Printf("%s in %s is linked to no repository now\n", p.Key, actor.Workspace.Slug)
		return nil
	}
	fmt.Printf("%s in %s takes pull requests from %s\n", p.Key, actor.Workspace.Slug, p.Repository)
	fmt.Printf("In that repository's settings on GitHub, add a webhook:\n")
	fmt.Printf("  Payload URL   https://<where this tracker is reached>%s\n", strings.Replace(httpapi.GitHubPattern, "{workspace}", actor.Workspace.ID, 1))
	fmt.Printf("  Content type  application/json\n")
	fmt.Printf("  Secret        what this prints: tracker webhook-secret --workspace %s --as %s\n", actor.Workspace.Slug, *as)
	fmt.Printf("  Events        Pull requests, Pull request reviews\n")
	return nil
}

// webhookSecret prints the secret one workspace's webhook is signed with,
// and a line end, so that it can be piped to where it is needed and is in
// no other output. It is derived, not stored: the same command gives the
// same answer for as long as the server's secret stands.
func webhookSecret(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("webhook-secret", flag.ContinueOnError)
	workspace := fs.String("workspace", "", "the workspace's address, such as checkout-team")
	as := fs.String("as", "", asHelp)
	if err := parse(fs, args); err != nil {
		return err
	}
	if *workspace == "" || *as == "" {
		return errors.New("give --workspace and --as")
	}
	server, err := githubSecret(os.Getenv("ZENTIK_GITHUB_WEBHOOK_SECRET_FILE"))
	if err != nil {
		return err
	}
	if server == nil {
		return errors.New("set ZENTIK_GITHUB_WEBHOOK_SECRET_FILE to the file the server reads its secret for GitHub from")
	}
	store, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	svc, err := newService(store, os.Getenv, nil)
	if err != nil {
		return err
	}
	actor, err := actingAs(ctx, svc, *as, *workspace)
	if err != nil {
		return err
	}
	if err := actor.MustOwn(); err != nil {
		return err
	}
	fmt.Printf("%s\n", github.WorkspaceSecret(server, actor.Workspace.ID))
	return nil
}

// gateReport prints what history shows for the phase 3 gate. It reads and
// changes nothing.
func gateReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("gate-report", flag.ContinueOnError)
	workspace := fs.String("workspace", "", "the workspace's address, such as checkout-team")
	as := fs.String("as", "", asHelp)
	if err := parse(fs, args); err != nil {
		return err
	}
	if *workspace == "" || *as == "" {
		return errors.New("give --workspace and --as")
	}
	store, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	svc, err := newService(store, os.Getenv, nil)
	if err != nil {
		return err
	}
	actor, err := actingAs(ctx, svc, *as, *workspace)
	if err != nil {
		return err
	}
	r, err := svc.GateReport(ctx, actor)
	if err != nil {
		return err
	}
	fmt.Printf("Issues agents took from Ready, handed over, and that are Done: %d\n", len(r.Finished))
	if len(r.Finished) > 0 {
		fmt.Printf("  %s\n", strings.Join(r.Finished, " "))
	}
	fmt.Printf("Changes by agents that needed an approver and name one: %d\n", r.Approved)
	fmt.Printf("Changes by agents that needed an approver and name none: %d\n", len(r.Unapproved))
	for _, line := range r.Unapproved {
		fmt.Printf("  %s\n", line)
	}
	fmt.Printf("Issues a merge on GitHub moved to Done: %d\n", len(r.Merged))
	for _, line := range r.Merged {
		fmt.Printf("  %s\n", line)
	}
	if len(r.Merged) > 0 {
		fmt.Println("  Nobody approved these here. Whether a person stood behind each merge is the repository's branch rules: check them against this list.")
	}
	if len(r.Unapproved) > 0 {
		return errors.New("history holds a risky change with no approver")
	}
	return nil
}

// mcpTokenHash reads the setting that holds the MCP server's secret as a
// hash. Anything but nothing or 64 hex digits stops the server: a mistyped
// value must not quietly leave the routes for agents open or shut.
func mcpTokenHash(setting string) ([]byte, error) {
	if setting == "" {
		return nil, nil
	}
	sum, err := hex.DecodeString(setting)
	if err != nil || len(sum) != 32 {
		return nil, errors.New(`ZENTIK_MCP_TOKEN_SHA256 must be 64 hex digits: the output of "tracker hash-secret"`)
	}
	return sum, nil
}

// hashSecret turns the MCP server's secret into the value the tracker is
// configured with. The secret comes on standard input, so it is not left in
// the shell's history or the process list.
func hashSecret(in io.Reader, out io.Writer) error {
	line, err := bufio.NewReader(io.LimitReader(in, 4096)).ReadString('\n')
	if err != nil && err != io.EOF {
		return err
	}
	secret := strings.TrimRight(line, "\r\n")
	if len(secret) < httpapi.MinMCPSecret {
		return fmt.Errorf("the secret must be at least %d characters; make one with: openssl rand -hex 32", httpapi.MinMCPSecret)
	}
	fmt.Fprintln(out, hex.EncodeToString(httpapi.HashMCPSecret(secret)))
	return nil
}
