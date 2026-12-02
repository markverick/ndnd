package repo

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/named-data/ndnd/repo/tlv"
	enc "github.com/named-data/ndnd/std/encoding"
	"github.com/named-data/ndnd/std/log"
)

type savedSubscription struct {
	Join     []byte
	Security tlv.SecurityConfigObject
}

func (r *Repo) subscriptionDir() string {
	return filepath.Join(r.config.StorageDir, "subscriptions")
}

func (r *Repo) subscriptionPath(group enc.Name) string {
	return filepath.Join(r.subscriptionDir(), fmt.Sprintf("%x.json", sha256.Sum256(group.Bytes())))
}

func readSubscription(path string) (record savedSubscription, err error) {
	wire, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(wire, &record)
	}
	return record, err
}

func (r *Repo) saveSubscription(cmd *tlv.SyncJoin, security *tlv.SecurityConfigObject) error {
	if err := os.MkdirAll(r.subscriptionDir(), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(r.subscriptionDir(), ".subscription-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())

	err = json.NewEncoder(file).Encode(savedSubscription{Join: cmd.Bytes(), Security: *security})
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), r.subscriptionPath(cmd.Group.Name))
}

func (r *Repo) updateSubscription(cmd *tlv.SyncJoin, security *tlv.SecurityConfigObject) error {
	record, err := readSubscription(r.subscriptionPath(cmd.Group.Name))
	if err != nil {
		return err
	}
	// Match the running group's additive trust-anchor updates.
	known := make(map[string]bool, len(record.Security.Anchors))
	for _, anchor := range record.Security.Anchors {
		known[string(anchor)] = true
	}
	for _, anchor := range security.Anchors {
		if !known[string(anchor)] {
			record.Security.Anchors = append(record.Security.Anchors, anchor)
			known[string(anchor)] = true
		}
	}
	record.Security.Schema = security.Schema
	return r.saveSubscription(cmd, &record.Security)
}

func (r *Repo) removeSubscription(group enc.Name) error {
	err := os.Remove(r.subscriptionPath(group))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (r *Repo) restoreSubscriptions() {
	dir := r.subscriptionDir()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		log.Warn(r, "Failed to list subscriptions", "err", err)
		return
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if err := r.restoreSubscription(path); err != nil {
			log.Warn(r, "Failed to restore subscription", "path", path, "err", err)
		}
	}
}

func (r *Repo) restoreSubscription(path string) error {
	record, err := readSubscription(path)
	if err != nil {
		return err
	}
	cmd, err := tlv.ParseSyncJoin(enc.NewBufferView(record.Join), false)
	if err != nil {
		return err
	}
	if cmd.Group == nil || len(cmd.Group.Name) == 0 ||
		cmd.Protocol == nil || !cmd.Protocol.Name.Equal(tlv.SyncProtocolSvsV3) ||
		r.subscriptionPath(cmd.Group.Name) != path {
		return fmt.Errorf("invalid saved subscription")
	}
	if err := r.applySubscription(cmd, &record.Security, false); err != nil {
		return err
	}
	log.Info(r, "Restored subscription", "group", cmd.Group.Name)
	return nil
}
