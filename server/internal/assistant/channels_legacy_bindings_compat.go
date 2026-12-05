package assistant

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strings"
)

// legacyBindings projects settled conversations for managers that only read the threads field.
func (b *channelThreadTopics) legacyBindings() map[string]*channelThread {
	if b == nil {
		return nil
	}
	rows := make(map[string]*channelThread)
	for key, id := range b.Aliases {
		if binding := b.Entities[id].Binding; binding.SessionID != "" {
			rows[key] = &binding
		}
	}
	return rows
}

// restoreThreadTopics imports older writes. Rows bound to the same conversation supply evidence of shared identity.
// Each import gets a fresh seed because the legacy rows cannot attest to the identity of an in-flight receipt.
func restoreThreadTopics(rows map[string]*channelThread, seed channelTopicID) *channelThreadTopics {
	b := newChannelThreadTopics()
	byConversation := make(map[[2]string]channelTopicID)
	for _, key := range slices.Sorted(maps.Keys(rows)) {
		binding := rows[key]
		if key == "" || binding == nil || binding.SessionID == "" {
			continue
		}
		conversation := [2]string{binding.MachineID, binding.SessionID}
		id := byConversation[conversation]
		if !id.present() {
			sum := sha256.Sum256([]byte(seed.value + key))
			id = channelTopicID{value: hex.EncodeToString(sum[:16])}
			byConversation[conversation] = id
			b.Entities[id] = channelTopic{Generation: 1, Binding: *binding}
		}
		topic := b.Entities[id]
		if binding.At.After(topic.Binding.At) {
			topic.Binding = *binding
		}
		if strings.HasPrefix(key, "v2:topic:") {
			topic.StructuredKey = key
		}
		b.Entities[id] = topic
		b.Aliases[key] = id
	}
	return b
}
