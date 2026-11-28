package baseline

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// RaiseAPILoginCapacity raises the API login's connection cap from 4 to
// APILoginRaisedLimit (#373). It needs the database owner and changes nothing
// else. A cap already raised reports applied=false; any other cap is refused
// for the operator to inspect.
func RaiseAPILoginCapacity(ctx context.Context, conn *pgx.Conn) (bool, error) {
	spec, err := LoginForGroup("aggro_render_api")
	if err != nil {
		return false, err
	}
	var limit int
	if err = conn.QueryRow(ctx, `SELECT rolconnlimit FROM pg_catalog.pg_roles WHERE rolname=$1`, spec.Name).Scan(&limit); err != nil {
		return false, errors.New("API login unavailable")
	}
	switch limit {
	case APILoginRaisedLimit:
		return false, nil
	case spec.ConnectionLimit:
	default:
		return false, errors.New("API login cap differs from the provisioned allocation")
	}
	if _, err = conn.Exec(ctx, `ALTER ROLE `+pgx.Identifier{spec.Name}.Sanitize()+` CONNECTION LIMIT 32`); err != nil {
		return false, errors.New("API login cap could not be raised")
	}
	return true, nil
}
