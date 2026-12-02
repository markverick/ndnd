package repo

import (
	"testing"

	"github.com/named-data/ndnd/repo/tlv"
	enc "github.com/named-data/ndnd/std/encoding"
	spec "github.com/named-data/ndnd/std/ndn/spec_2022"
	"github.com/stretchr/testify/require"
)

func TestSubscriptionStorage(t *testing.T) {
	config := &Config{StorageDir: t.TempDir()}
	repo := NewRepo(config)
	group, err := enc.NameFromStr("/test/workspace/root")
	require.NoError(t, err)
	cmd := &tlv.SyncJoin{
		Protocol: &spec.NameContainer{Name: tlv.SyncProtocolSvsV3},
		Group:    &spec.NameContainer{Name: group},
	}
	security := &tlv.SecurityConfigObject{Schema: []byte{1}, Anchors: [][]byte{{2}}}
	require.NoError(t, repo.saveSubscription(cmd, security))

	repo = NewRepo(config)
	path := repo.subscriptionPath(group)
	saved, err := readSubscription(path)
	require.NoError(t, err)
	require.Equal(t, cmd.Bytes(), saved.Join)
	require.Equal(t, *security, saved.Security)

	updated := &tlv.SecurityConfigObject{Schema: []byte{3}, Anchors: [][]byte{{4}, {4}}}
	require.NoError(t, repo.updateSubscription(cmd, updated))
	saved, err = readSubscription(path)
	require.NoError(t, err)
	require.Equal(t, tlv.SecurityConfigObject{Schema: []byte{3}, Anchors: [][]byte{{2}, {4}}}, saved.Security)

	require.NoError(t, repo.removeSubscription(group))
	require.NoFileExists(t, path)
}
