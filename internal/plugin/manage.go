package plugin

// Trusted authors and the small package queries.

import (
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	pta "github.com/lazygophers/aidog/internal/db/ent/maindb/plugintrustedauthor"
)

// TrustedAuthor is one public key the user trusts for sideloads.
type TrustedAuthor struct {
	Fingerprint string `json:"fingerprint"`
	Alias       string `json:"alias"`
	AddedAt     int64  `json:"added_at"`
}

// TrustedAdd stores or replaces a trusted key.
func (m *Manager) TrustedAdd(alias, pubkey string) (*TrustedAuthor, error) {
	pubkey, alias = strings.TrimSpace(pubkey), strings.TrimSpace(alias)
	fp, err := fingerprint(pubkey)
	if err != nil {
		return nil, err
	}
	if _, err := PublicKeyFromB64(pubkey); err != nil {
		return nil, err
	}
	at := now()
	err = m.d.Main.Writer.PluginTrustedAuthor.Create().SetID(fp).SetAlias(alias).SetPubkeyB64(pubkey).SetAddedAt(at).
		OnConflictColumns(pta.FieldID).Update(func(u *maindb.PluginTrustedAuthorUpsert) {
		u.UpdateAlias().UpdatePubkeyB64().UpdateAddedAt()
	}).Exec(db.Bg)
	return &TrustedAuthor{fp, alias, at}, err
}

// TrustedList is the trusted keys, oldest first.
func (m *Manager) TrustedList() ([]TrustedAuthor, error) {
	rows, err := trustedAuthors(m.d)
	out := []TrustedAuthor{}
	for _, r := range rows {
		out = append(out, TrustedAuthor{r.fingerprint, r.alias, r.added})
	}
	return out, err
}

// TrustedRemove forgets a key.
func (m *Manager) TrustedRemove(fp string) error {
	_, err := m.d.Main.Writer.PluginTrustedAuthor.Delete().Where(pta.ID(fp)).Exec(db.Bg)
	return err
}

// UninstallImpact lists, per platform code, the groups that would lose it.
func (m *Manager) UninstallImpact(id string) ([][2]any, error) { return uninstallImpact(m.d, id) }

// InstalledPlatformIDs are the platform rows served by an enabled plugin.
func (m *Manager) InstalledPlatformIDs() ([]int64, error) { return installedPlatformIDs(m.d) }
