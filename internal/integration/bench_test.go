package integration_test

import (
	"fmt"
	"testing"

	entsql "entgo.io/ent/dialect/sql"

	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/internal/integration/db/admin"
	"github.com/go-sphere/protent/internal/integration/db/sample"
	"github.com/go-sphere/protent/internal/integration/dbpb"
	ent "github.com/go-sphere/protent/internal/integration/entdb"
	entadmin "github.com/go-sphere/protent/internal/integration/entdb/admin"
	entsample "github.com/go-sphere/protent/internal/integration/entdb/sample"
	"github.com/go-sphere/protent/internal/integration/nextid"
)

// The benchmarks compare the client with that of ent, on the same tables and the same
// connection pool.

// openBoth returns both clients on a new database.
func openBoth(b *testing.B) (*db.Client, *ent.Client) {
	b.Helper()
	drv := openEmpty(b)
	client := db.NewClient(drv)
	if err := client.Migrate(b.Context()); err != nil {
		b.Fatal(err)
	}
	return client, ent.NewClient(ent.Driver(entsql.OpenDB(drv.Dialect(), drv.DB())))
}

func saveAdmins(b *testing.B, client *db.Client, n int) []*dbpb.Admin {
	b.Helper()
	creates := make([]*db.AdminCreate, n)
	for i := range creates {
		creates[i] = client.Admin.Create().
			SetUsername(fmt.Sprintf("user%d", i)).
			SetNickname("nickname").
			SetPassword("password").
			SetRoles([]string{"admin", "editor"})
	}
	return must[[]*dbpb.Admin](b)(client.Admin.CreateBulk(creates...).Save(b.Context()))
}

func BenchmarkGet(b *testing.B) {
	client, old := openBoth(b)
	id := saveAdmins(b, client, 100)[50].Id
	b.Run("protent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			must[*dbpb.Admin](b)(client.Admin.Get(b.Context(), id))
		}
	})
	b.Run("ent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			must[*ent.Admin](b)(old.Admin.Get(b.Context(), id))
		}
	})
}

func BenchmarkQuery(b *testing.B) {
	client, old := openBoth(b)
	saveAdmins(b, client, 1000)
	b.Run("protent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			must[[]*dbpb.Admin](b)(client.Admin.Query().
				Where(admin.UsernameHasPrefix("user"), admin.CreatedAtGT(0)).
				Order(admin.ById()).
				Limit(100).
				All(b.Context()))
		}
	})
	b.Run("ent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			must[[]*ent.Admin](b)(old.Admin.Query().
				Where(entadmin.UsernameHasPrefix("user"), entadmin.CreatedAtGT(0)).
				Order(entadmin.ByID()).
				Limit(100).
				All(b.Context()))
		}
	})
}

func BenchmarkCreate(b *testing.B) {
	client, old := openBoth(b)
	n := 0 // both write to the same table
	b.Run("protent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			n++
			must[*dbpb.Admin](b)(client.Admin.Create().
				SetUsername(fmt.Sprintf("user%d", n)).
				SetPassword("password").
				SetRoles([]string{"admin"}).
				Save(b.Context()))
		}
	})
	b.Run("ent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			n++
			must[*ent.Admin](b)(old.Admin.Create().
				SetID(nextid.Next()).
				SetUsername(fmt.Sprintf("user%d", n)).
				SetPassword("password").
				SetRoles([]string{"admin"}).
				Save(b.Context()))
		}
	})
}

func BenchmarkCreateBulk(b *testing.B) {
	const rows = 100
	client, old := openBoth(b)
	n := 0
	b.Run("protent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			creates := make([]*db.AdminCreate, rows)
			for i := range creates {
				n++
				creates[i] = client.Admin.Create().
					SetUsername(fmt.Sprintf("user%d", n)).
					SetPassword("password").
					SetRoles([]string{"admin"})
			}
			must[[]*dbpb.Admin](b)(client.Admin.CreateBulk(creates...).Save(b.Context()))
		}
	})
	b.Run("ent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			creates := make([]*ent.AdminCreate, rows)
			for i := range creates {
				n++
				creates[i] = old.Admin.Create().
					SetID(nextid.Next()).
					SetUsername(fmt.Sprintf("user%d", n)).
					SetPassword("password").
					SetRoles([]string{"admin"})
			}
			must[[]*ent.Admin](b)(old.Admin.CreateBulk(creates...).Save(b.Context()))
		}
	})
}

func BenchmarkUpdateOne(b *testing.B) {
	client, old := openBoth(b)
	id := saveAdmins(b, client, 100)[50].Id
	n := 0 // MySQL does less if nothing changes
	b.Run("protent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			n++
			must[*dbpb.Admin](b)(client.Admin.UpdateOneID(id).SetNickname(fmt.Sprintf("name%d", n)).Save(b.Context()))
		}
	})
	b.Run("ent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			n++
			must[*ent.Admin](b)(old.Admin.UpdateOneID(id).SetNickname(fmt.Sprintf("name%d", n)).Save(b.Context()))
		}
	})
}

// BenchmarkLoad reads 100 rows and the 5 that point to each of them, with the columns
// that both clients know.
func BenchmarkLoad(b *testing.B) {
	const parents, children = 100, 5
	client, old := openBoth(b)
	create := func(rows []*db.SampleCreate) []*dbpb.Sample {
		return must[[]*dbpb.Sample](b)(client.Sample.CreateBulk(rows...).Save(b.Context()))
	}
	rows := make([]*db.SampleCreate, parents)
	for i := range rows {
		rows[i] = client.Sample.Create().SetCode(fmt.Sprintf("parent%d", i)).SetI32(1)
	}
	rows, saved := nil, create(rows)
	for i, p := range saved {
		for j := range children {
			rows = append(rows, client.Sample.Create().SetCode(fmt.Sprintf("child%d.%d", i, j)).SetParentId(p.Id))
		}
	}
	create(rows)
	b.Run("protent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ms := must[[]*dbpb.Sample](b)(client.Sample.Query().Where(sample.I32EQ(1)).Select(entsample.Columns...).All(b.Context()))
			of := must[map[int64][]*dbpb.Sample](b)(client.Sample.LoadSampleByParentId(b.Context(), ms, func(q *db.SampleQuery) {
				q.Select(entsample.Columns...)
			}))
			if len(ms) != parents || len(of[ms[0].Id]) != children {
				b.Fatal(len(ms), len(of))
			}
		}
	})
	b.Run("ent", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ms := must[[]*ent.Sample](b)(old.Sample.Query().Where(entsample.I32EQ(1)).WithChildren().All(b.Context()))
			if len(ms) != parents || len(ms[0].Edges.Children) != children {
				b.Fatal(len(ms))
			}
		}
	})
}
