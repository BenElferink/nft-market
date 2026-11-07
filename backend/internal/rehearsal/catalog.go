package rehearsal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

type Digest struct {
	Rows   int64  `json:"rows"`
	SHA256 string `json:"sha256"`
}
type Snapshot struct {
	Tables     map[string]Digest `json:"tables"`
	Catalog    map[string]Digest `json:"catalog"`
	Invariants map[string]Digest `json:"invariants"`
}

// Only local representative fixture data is scanned. No unbounded target scanner.
func fingerprint(ctx context.Context, p store.Querier, sql string, args ...any) (Digest, error) {
	rows, err := p.Query(ctx, sql, args...)
	if err != nil {
		return Digest{}, err
	}
	defer rows.Close()
	h := sha256.New()
	var n int64
	for rows.Next() {
		var s string
		if err = rows.Scan(&s); err != nil {
			return Digest{}, err
		}
		n++
		if n > 10000 || len(s) > 4*1024*1024 {
			return Digest{}, errors.New("rehearsal data exceeds bounded fixture")
		}
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	if err = rows.Err(); err != nil {
		return Digest{}, err
	}
	return Digest{n, hex.EncodeToString(h.Sum(nil))}, nil
}

var catalogs = map[string]string{
	"viewDefinitions":  `SELECT jsonb_build_array(n.nspname,c.relname,pg_get_viewdef(c.oid,true),c.reloptions)::text FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') AND c.relkind IN('v','m') ORDER BY n.nspname,c.relname`,
	"columnACL":        `SELECT jsonb_build_array(n.nspname,c.relname,a.attname,CASE WHEN x.grantee=0 THEN 'PUBLIC' ELSE pg_get_userbyid(x.grantee) END,pg_get_userbyid(x.grantor),x.privilege_type,x.is_grantable)::text FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid JOIN pg_namespace n ON n.oid=c.relnamespace CROSS JOIN LATERAL aclexplode(a.attacl) x WHERE n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') AND a.attnum>0 AND NOT a.attisdropped ORDER BY 1`,
	"databaseACL":      `SELECT jsonb_build_array(d.datname,CASE WHEN x.grantee=0 THEN 'PUBLIC' ELSE pg_get_userbyid(x.grantee) END,pg_get_userbyid(x.grantor),x.privilege_type,x.is_grantable)::text FROM pg_database d CROSS JOIN LATERAL aclexplode(COALESCE(d.datacl,acldefault('d',d.datdba))) x WHERE d.datname=current_database() ORDER BY 1`,
	"columns":          `SELECT jsonb_build_array(n.nspname,c.relname,a.attname,format_type(a.atttypid,a.atttypmod),a.attnotnull,a.attidentity,a.attgenerated,pg_get_expr(d.adbin,d.adrelid))::text FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid JOIN pg_namespace n ON n.oid=c.relnamespace LEFT JOIN pg_attrdef d ON d.adrelid=a.attrelid AND d.adnum=a.attnum WHERE n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') AND a.attnum>0 AND NOT a.attisdropped AND c.relkind IN('r','p','v','m','S') ORDER BY n.nspname,c.relname,a.attnum`,
	"relations":        `SELECT jsonb_build_array(n.nspname,c.relname,c.relkind,pg_get_userbyid(c.relowner),c.relrowsecurity,c.relforcerowsecurity,c.reloptions)::text FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') ORDER BY n.nspname,c.relname`,
	"indexes":          `SELECT jsonb_build_array(n.nspname,c.relname,pg_get_indexdef(i.indexrelid),i.indisvalid,i.indisready,i.indisunique)::text FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') ORDER BY n.nspname,c.relname`,
	"constraints":      `SELECT jsonb_build_array(n.nspname,c.relname,x.conname,pg_get_constraintdef(x.oid),x.convalidated,x.condeferrable,x.condeferred)::text FROM pg_constraint x JOIN pg_class c ON c.oid=x.conrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') ORDER BY n.nspname,c.relname,x.conname`,
	"functions":        `SELECT jsonb_build_array(n.nspname,p.proname,pg_get_function_identity_arguments(p.oid),pg_get_functiondef(p.oid),pg_get_userbyid(p.proowner),p.prosecdef,p.proconfig)::text FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') ORDER BY n.nspname,p.proname,pg_get_function_identity_arguments(p.oid)`,
	"functionACL":      `SELECT jsonb_build_array(n.nspname,p.proname,pg_get_function_identity_arguments(p.oid),CASE WHEN a.grantee=0 THEN 'PUBLIC' ELSE pg_get_userbyid(a.grantee) END,pg_get_userbyid(a.grantor),a.privilege_type,a.is_grantable)::text FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace CROSS JOIN LATERAL aclexplode(COALESCE(p.proacl,acldefault('f',p.proowner))) a WHERE n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') ORDER BY 1`,
	"relationACL":      `SELECT jsonb_build_array(n.nspname,c.relname,CASE WHEN a.grantee=0 THEN 'PUBLIC' ELSE pg_get_userbyid(a.grantee) END,pg_get_userbyid(a.grantor),a.privilege_type,a.is_grantable)::text FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace CROSS JOIN LATERAL aclexplode(COALESCE(c.relacl,acldefault(CASE WHEN c.relkind='S' THEN 'S'::"char" ELSE 'r'::"char" END,c.relowner))) a WHERE n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') ORDER BY 1`,
	"schemaACL":        `SELECT jsonb_build_array(n.nspname,pg_get_userbyid(n.nspowner),CASE WHEN a.grantee=0 THEN 'PUBLIC' ELSE pg_get_userbyid(a.grantee) END,pg_get_userbyid(a.grantor),a.privilege_type,a.is_grantable)::text FROM pg_namespace n CROSS JOIN LATERAL aclexplode(COALESCE(n.nspacl,acldefault('n',n.nspowner))) a WHERE n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') ORDER BY 1`,
	"triggers":         `SELECT jsonb_build_array(n.nspname,c.relname,t.tgname,t.tgenabled,pg_get_triggerdef(t.oid))::text FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') AND NOT t.tgisinternal ORDER BY n.nspname,c.relname,t.tgname`,
	"extensions":       `SELECT jsonb_build_array(e.extname,e.extversion,n.nspname,pg_get_userbyid(e.extowner))::text FROM pg_extension e JOIN pg_namespace n ON n.oid=e.extnamespace ORDER BY e.extname`,
	"databaseDefaults": `SELECT jsonb_build_array(d.datname,pg_encoding_to_char(d.encoding),d.datcollate,d.datctype,pg_get_userbyid(d.datdba),d.datconnlimit,d.datconfig)::text FROM (SELECT d.*,ARRAY(SELECT unnest(s.setconfig) FROM pg_db_role_setting s WHERE s.setdatabase=d.oid AND s.setrole=0 ORDER BY 1) AS datconfig FROM pg_database d WHERE d.datname=current_database()) d`,
	"roleDefaults":     `SELECT jsonb_build_array(r.rolname,s.setconfig)::text FROM pg_db_role_setting s JOIN pg_roles r ON r.oid=s.setrole WHERE s.setdatabase=(SELECT oid FROM pg_database WHERE datname=current_database()) ORDER BY r.rolname`,
	"roles":            `SELECT jsonb_build_array(rolname,rolcanlogin,rolsuper,rolcreatedb,rolcreaterole,rolreplication,rolbypassrls,rolinherit,rolconnlimit,rolvaliduntil,rolconfig)::text FROM pg_roles WHERE rolname LIKE 'aggro_render_%' ORDER BY rolname`,
	"memberships":      `SELECT jsonb_build_array(parent.rolname,member.rolname,m.admin_option,m.inherit_option,m.set_option)::text FROM pg_auth_members m JOIN pg_roles parent ON parent.oid=m.roleid JOIN pg_roles member ON member.oid=m.member WHERE member.rolname LIKE 'aggro_render_%' ORDER BY 1`,
	"defaultACL":       `SELECT jsonb_build_array(pg_get_userbyid(d.defaclrole),COALESCE(n.nspname,''),d.defaclobjtype,CASE WHEN a.grantee=0 THEN 'PUBLIC' ELSE pg_get_userbyid(a.grantee) END,pg_get_userbyid(a.grantor),a.privilege_type,a.is_grantable)::text FROM pg_default_acl d LEFT JOIN pg_namespace n ON n.oid=d.defaclnamespace CROSS JOIN LATERAL aclexplode(d.defaclacl) a ORDER BY 1`,
}

func Capture(ctx context.Context, p store.Querier) (Snapshot, error) {
	s := Snapshot{map[string]Digest{}, map[string]Digest{}, map[string]Digest{}}
	rows, err := p.Query(ctx, `SELECT schemaname,tablename FROM pg_tables WHERE schemaname IN('catalogue','application','operations','authorizer','console_auth','console_observe') ORDER BY schemaname,tablename`)
	if err != nil {
		return s, err
	}
	var tables [][2]string
	for rows.Next() {
		var n, t string
		if err = rows.Scan(&n, &t); err != nil {
			rows.Close()
			return s, err
		}
		tables = append(tables, [2]string{n, t})
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return s, err
	}
	for _, t := range tables {
		q := pgx.Identifier{t[0], t[1]}.Sanitize()
		d, e := fingerprint(ctx, p, `SELECT to_jsonb(t)::text FROM `+q+` t ORDER BY to_jsonb(t)::text`)
		if e != nil {
			return s, fmt.Errorf("table %s: %w", q, e)
		}
		s.Tables[t[0]+"."+t[1]] = d
	}
	for name, q := range catalogs {
		d, e := fingerprint(ctx, p, q)
		if e != nil {
			return s, fmt.Errorf("catalog %s: %w", name, e)
		}
		s.Catalog[name] = d
	}
	for name, q := range invariantQueries {
		d, e := fingerprint(ctx, p, q)
		if e != nil {
			return s, fmt.Errorf("invariant %s: %w", name, e)
		}
		s.Invariants[name] = d
	}
	for name, q := range recoveryInvariantQueries {
		d, e := fingerprint(ctx, p, q)
		if e != nil {
			return s, fmt.Errorf("recovery invariant %s: %w", name, e)
		}
		s.Invariants[name] = d
	}
	rows, err = p.Query(ctx, `SELECT n.nspname,c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind='S' AND n.nspname IN('catalogue','application','operations','authorizer','console_auth','console_observe') ORDER BY c.relname`)
	if err != nil {
		return s, err
	}
	var seqs [][2]string
	for rows.Next() {
		var n, t string
		if err = rows.Scan(&n, &t); err != nil {
			rows.Close()
			return s, err
		}
		seqs = append(seqs, [2]string{n, t})
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return s, err
	}
	for _, t := range seqs {
		q := pgx.Identifier{t[0], t[1]}.Sanitize()
		d, e := fingerprint(ctx, p, `SELECT jsonb_build_array(last_value,is_called)::text FROM `+q)
		if e != nil {
			return s, e
		}
		s.Catalog["sequence:"+t[1]] = d
	}
	return s, nil
}
func Equal(a, b Snapshot) error {
	for label, pair := range map[string][2]map[string]Digest{"tables": {a.Tables, b.Tables}, "catalog": {a.Catalog, b.Catalog}, "invariants": {a.Invariants, b.Invariants}} {
		names := map[string]bool{}
		for n := range pair[0] {
			names[n] = true
		}
		for n := range pair[1] {
			names[n] = true
		}
		var different []string
		for n := range names {
			left, ok := pair[0][n]
			right, other := pair[1][n]
			if !ok || !other || left != right {
				different = append(different, n)
			}
		}
		if len(different) > 0 {
			sort.Strings(different)
			return fmt.Errorf("restore %s differ: %s", label, strings.Join(different, ", "))
		}
	}
	return nil
}
