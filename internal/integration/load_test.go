package integration_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/internal/integration/db/admin"
	"github.com/go-sphere/protent/internal/integration/db/adminsession"
	"github.com/go-sphere/protent/internal/integration/db/reply"
	"github.com/go-sphere/protent/internal/integration/dbpb"
	"github.com/go-sphere/protent/internal/integration/other"
)

// openCounted returns a client, and the number of statements it has run.
func openCounted(t *testing.T) (*db.Client, *int) {
	t.Helper()
	n := new(int)
	client := db.NewClient(protent.WrapDriver(openEmpty(t), func(ctx context.Context, _ string, _ []any, next func(context.Context) error) error {
		*n++
		return next(ctx)
	}))
	if err := client.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return client, n
}

func TestLoad(t *testing.T) {
	client, statements := openCounted(t)
	ctx := t.Context()
	newAdmin := func(name string) *dbpb.Admin {
		return must[*dbpb.Admin](t)(client.Admin.Create().SetUsername(name).SetPassword("p").Save(ctx))
	}
	newSession := func(uid, expires int64, key string) *dbpb.AdminSession {
		return must[*dbpb.AdminSession](t)(client.AdminSession.Create().SetUid(uid).SetSessionKey(key).SetExpires(expires).Save(ctx))
	}
	root, bob, idle := newAdmin("root"), newAdmin("bob"), newAdmin("idle")
	late, early := newSession(root.Id, 9, "late"), newSession(root.Id, 1, "early")
	bobs, lost, unset := newSession(bob.Id, 5, "bobs"), newSession(-5, 5, "lost"), newSession(0, 5, "unset")
	admins := []*dbpb.Admin{root, bob, idle, root}

	*statements = 0
	users := must[map[int64]*dbpb.Admin](t)(client.AdminSession.LoadUid(ctx, []*dbpb.AdminSession{late, early, bobs, lost, unset}))
	if len(users) != 2 || users[root.Id].GetUsername() != "root" || users[bob.Id].GetUsername() != "bob" {
		t.Errorf("LoadUid: %v", users)
	}
	keys := func(ms []*dbpb.AdminSession) (out []string) {
		for _, m := range ms {
			out = append(out, m.SessionKey)
		}
		return out
	}
	sessions := must[map[int64][]*dbpb.AdminSession](t)(client.Admin.LoadAdminSessionByUid(ctx, admins, func(q *db.AdminSessionQuery) {
		q.Order(adminsession.ByExpires())
	}))
	if len(sessions) != 2 || !slices.Equal(keys(sessions[root.Id]), []string{"early", "late"}) || !slices.Equal(keys(sessions[bob.Id]), []string{"bobs"}) {
		t.Errorf("LoadAdminSessionByUid: %v", sessions)
	}
	if *statements != 2 {
		t.Errorf("%d statements, want one for each call", *statements)
	}

	// Or must not widen the query to the sessions of others, and the rows need the
	// column that Select leaves out.
	sessions = must[map[int64][]*dbpb.AdminSession](t)(client.Admin.LoadAdminSessionByUid(ctx, []*dbpb.Admin{root}, func(q *db.AdminSessionQuery) {
		q.Where(adminsession.Or(adminsession.ExpiresGT(4), adminsession.SessionKeyEQ("bobs"))).Select(adminsession.FieldSessionKey)
	}))
	if len(sessions) != 1 || !slices.Equal(keys(sessions[root.Id]), []string{"late"}) || sessions[root.Id][0].Expires != 0 {
		t.Errorf("with a filter: %v", sessions)
	}

	// Load<Col> accepts the same query options (Select, Where) and rejects Limit/Offset.
	filteredUsers := must[map[int64]*dbpb.Admin](t)(client.AdminSession.LoadUid(ctx, []*dbpb.AdminSession{late, early, bobs, lost, unset}, func(q *db.AdminQuery) {
		q.Select(admin.FieldUsername).Where(admin.UsernameEQ("root"))
	}))
	if len(filteredUsers) != 1 || filteredUsers[root.Id].GetUsername() != "root" || filteredUsers[root.Id].GetPassword() != "" {
		t.Errorf("LoadUid with options: %v", filteredUsers)
	}

	*statements = 0
	users, err := client.AdminSession.LoadUid(ctx, []*dbpb.AdminSession{unset})
	if err != nil || users == nil || len(users) != 0 {
		t.Errorf("without references: %v, %v", users, err)
	}
	sessions, err = client.Admin.LoadAdminSessionByUid(ctx, nil)
	if err != nil || sessions == nil || len(sessions) != 0 {
		t.Errorf("without messages: %v, %v", sessions, err)
	}
	for name, page := range map[string]func(*db.AdminSessionQuery){
		"Limit":  func(q *db.AdminSessionQuery) { q.Limit(1) },
		"Offset": func(q *db.AdminSessionQuery) { q.Offset(1) },
	} {
		if _, err := client.Admin.LoadAdminSessionByUid(ctx, admins, page); !protent.IsValidationError(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, page := range map[string]func(*db.AdminQuery){
		"Limit":  func(q *db.AdminQuery) { q.Limit(1) },
		"Offset": func(q *db.AdminQuery) { q.Offset(1) },
	} {
		if _, err := client.AdminSession.LoadUid(ctx, []*dbpb.AdminSession{late}, page); !protent.IsValidationError(err) {
			t.Errorf("LoadUid %s: %v", name, err)
		}
	}
	if *statements != 0 {
		t.Errorf("%d statements, want none", *statements)
	}

	broken := func(s *sql.Selector) { s.AddError(errors.New("broken predicate")) }
	if _, err := client.Admin.LoadAdminSessionByUid(ctx, admins, func(q *db.AdminSessionQuery) { q.Where(broken) }); err == nil {
		t.Error("the error of a predicate is lost")
	}
}

// TestLoadMany has more keys than SQLite accepts in a statement.
func TestLoadMany(t *testing.T) {
	client, statements := openCounted(t)
	ctx := t.Context()
	settings := make([]*dbpb.Setting, 40000)
	ids := make([]string, len(settings))
	for i := range settings {
		ids[i] = fmt.Sprintf("s%05d", i)
		settings[i] = &dbpb.Setting{Id: ids[i]}
	}
	ticket := must[*other.Ticket](t)(client.Ticket.Create().SetCode("a").Save(ctx))
	for _, id := range []string{ids[0], ids[39999]} {
		if err := client.Setting.Create().SetId(id).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if err := client.Reply.Create().SetTicketId(ticket.Id).SetSettingId(id).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	*statements = 0
	found := must[map[string]*dbpb.Setting](t)(client.Setting.GetMany(ctx, ids))
	if len(found) != 2 || found[ids[0]] == nil || found[ids[39999]] == nil {
		t.Errorf("GetMany: %v", found)
	}
	replies := must[map[string][]*other.Reply](t)(client.Setting.LoadReplyBySettingId(ctx, settings, func(q *db.ReplyQuery) {
		q.Where(reply.TicketIdEQ(ticket.Id))
	}))
	if len(replies) != 2 || len(replies[ids[0]]) != 1 || len(replies[ids[39999]]) != 1 {
		t.Errorf("LoadReplyBySettingId: %v", replies)
	}
	if *statements != 8 {
		t.Errorf("%d statements, want 4 for each call", *statements)
	}
}

// TestLoadOptional has references that can be NULL, a string key, and a table that
// references itself.
func TestLoadOptional(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	if err := client.Setting.Create().SetId("s").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	ticket := must[*other.Ticket](t)(client.Ticket.Create().SetCode("a").Save(ctx))
	first := must[*other.Reply](t)(client.Reply.Create().SetTicketId(ticket.Id).Save(ctx))
	second := must[*other.Reply](t)(client.Reply.Create().SetTicketId(ticket.Id).SetParentId(first.Id).SetSettingId("s").Save(ctx))

	parents := must[map[int64]*other.Reply](t)(client.Reply.LoadParentId(ctx, []*other.Reply{first, second}))
	if len(parents) != 1 || parents[first.Id] == nil {
		t.Errorf("LoadParentId: %v", parents)
	}
	children := must[map[int64][]*other.Reply](t)(client.Reply.LoadReplyByParentId(ctx, []*other.Reply{first, second}))
	if len(children) != 1 || len(children[first.Id]) != 1 || children[first.Id][0].Id != second.Id {
		t.Errorf("LoadReplyByParentId: %v", children)
	}
	settings := must[map[string]*dbpb.Setting](t)(client.Reply.LoadSettingId(ctx, []*other.Reply{first, second}))
	if len(settings) != 1 || settings["s"] == nil {
		t.Errorf("LoadSettingId: %v", settings)
	}
	replies := must[map[string][]*other.Reply](t)(client.Setting.LoadReplyBySettingId(ctx, []*dbpb.Setting{settings["s"]}))
	if len(replies["s"]) != 1 || replies["s"][0].Id != second.Id {
		t.Errorf("LoadReplyBySettingId: %v", replies)
	}
}
