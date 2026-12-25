package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/address"
	"github.com/go-sphere/protent/examples/shop/internal/db/session"
	"github.com/go-sphere/protent/examples/shop/internal/db/user"
)

// Hash stands in for a password hash such as bcrypt.
func Hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Register creates a user from the message of the request. Fields a client
// must not choose are overwritten.
func (s *Service) Register(ctx context.Context, u *shopdb.User) (*shopdb.User, error) {
	created, err := s.db.User.Create().
		SetUser(u, protent.Except(user.FieldRole, user.FieldStatus, user.FieldBalance)).
		SetPassword(Hash(u.Password)).
		Save(ctx)
	if protent.IsConstraintError(err) {
		return nil, ErrEmailTaken
	}
	return created, err
}

// Login checks the password and starts a session.
func (s *Service) Login(ctx context.Context, email, password, token string, ip uint32) (*shopdb.Session, error) {
	u, err := s.db.User.Query().
		Where(user.EmailEQ(email), user.StatusEQ(shopdb.UserStatus_USER_STATUS_ACTIVE)).
		Only(ctx)
	if protent.IsNotFound(err) || err == nil && u.Password != Hash(password) {
		return nil, ErrLogin
	}
	if err != nil {
		return nil, err
	}
	var created *shopdb.Session
	err = s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		now := time.Now()
		if err := tx.User.UpdateOneID(u.Id).SetLastLoginAt(timestamppb.New(now)).Exec(ctx); err != nil {
			return err
		}
		created, err = tx.Session.Create().
			SetUserId(u.Id).
			SetTokenHash(Hash(token)).
			SetClientIpv4(ip).
			SetExpiresAt(timestamppb.New(now.Add(24 * time.Hour))).
			Save(ctx)
		return err
	})
	return created, err
}

// Authenticate returns the user of a session that is still valid.
func (s *Service) Authenticate(ctx context.Context, token string) (*shopdb.User, error) {
	return s.db.User.Query().
		Where(
			user.StatusEQ(shopdb.UserStatus_USER_STATUS_ACTIVE),
			user.HasSessionByUserIdWith(
				session.TokenHashEQ(Hash(token)),
				session.RevokedAtIsNil(),
				session.ExpiresAtGT(time.Now()),
			),
		).
		Only(ctx)
}

// Block blocks a user and ends all sessions.
func (s *Service) Block(ctx context.Context, actor, id int64) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		if err := tx.User.UpdateOneID(id).SetStatus(shopdb.UserStatus_USER_STATUS_BLOCKED).Exec(ctx); err != nil {
			return err
		}
		n, err := tx.Session.Update().
			Where(session.UserIdEQ(id), session.RevokedAtIsNil()).
			SetRevokedAt(timestamppb.Now()).
			Save(ctx)
		if err != nil {
			return err
		}
		return audit(ctx, tx, &actor, "user.block", map[string]any{"user_id": id, "sessions": n})
	})
}

// UpdateUser changes the fields that the mask names. A path that is not a
// column is an error.
func (s *Service) UpdateUser(ctx context.Context, req *shopv1.UpdateUserRequest) (*shopdb.User, error) {
	return s.db.User.UpdateOneID(req.User.Id).
		SetUser(req.User, protent.Only(req.UpdateMask.GetPaths()...)).
		Save(ctx)
}

// SetDefaultAddress makes one address the default and the others not.
func (s *Service) SetDefaultAddress(ctx context.Context, userID, id int64) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		if err := tx.Address.Update().
			Where(address.UserIdEQ(userID), address.IdNEQ(id)).
			SetIsDefault(false).
			Exec(ctx); err != nil {
			return err
		}
		return tx.Address.UpdateOneID(id).Where(address.UserIdEQ(userID)).SetIsDefault(true).Exec(ctx)
	})
}

// UserWithAddresses returns a user and the addresses, the default one first.
func (s *Service) UserWithAddresses(ctx context.Context, id int64) (*shopdb.User, error) {
	u, err := s.db.User.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	u.Addresses, err = s.db.Address.Query().
		Where(address.UserIdEQ(id)).
		Order(address.ByIsDefault(sql.OrderDesc()), address.ById()).
		All(ctx)
	return u, err
}

// Invited returns everyone a user invited, directly or not, with the distance.
// The recursion is written by hand, and the rows are still messages.
func (s *Service) Invited(ctx context.Context, id int64, maxDepth int) ([]*shopdb.User, error) {
	return s.db.User.Raw(ctx, `
		WITH RECURSIVE tree (id, depth) AS (
			SELECT id, 1 FROM users WHERE inviter_id = ?
			UNION ALL
			SELECT u.id, tree.depth + 1 FROM users u JOIN tree ON u.inviter_id = tree.id WHERE tree.depth < ?
		)
		SELECT u.* FROM users u JOIN tree ON tree.id = u.id ORDER BY tree.depth, u.id`, id, maxDepth)
}
