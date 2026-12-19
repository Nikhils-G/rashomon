// TestEnvRefuseWithUnknown: ${NAME:?msg} refuses the file in env0 even when
// another key of the file is Unknown, so every key the model is sure of reads
// as Env. Before, an Unknown key held the refusal back and later keys read as
// fixed values. The readings were checked with compose-go v2.9.1 through
// oracle/harness/compose (env0 and env1 merged): APP_ENV, DB_PASSWORD (and CFG)
// depend on the environment; the bare non-identifier key is never set.
package compose

import "testing"

func TestEnvRefuseWithUnknown(t *testing.T) {
	check(t, "required then a bare dotted key",
		"DB_PASSWORD=${DB_PASSWORD:?set DB_PASSWORD}\nspring.profiles.active\nAPP_ENV=production\n",
		ok(env("APP_ENV"), env("DB_PASSWORD"), unk("spring.profiles.active")))
	check(t, "unknown default then required",
		"CFG=${CFG:-{\"debug\":false}}\nDB_PASSWORD=${DB_PASSWORD:?set}\nAPP_ENV=production\n",
		ok(env("APP_ENV"), unk("CFG"), env("DB_PASSWORD")))
}
