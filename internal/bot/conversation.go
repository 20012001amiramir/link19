package bot

import (
	"sync"
	"time"
)

// ConversationStep represents the current step in a multi-step flow
type ConversationStep int

const (
	StepNone ConversationStep = iota

	// SmartLink Builder Steps
	StepSmartLinkIOS
	StepSmartLinkAndroid
	StepSmartLinkDefault
	StepSmartLinkConfirm
)

// ConversationState holds the state of an ongoing conversation
type ConversationState struct {
	Step      ConversationStep
	Data      map[string]string
	MessageID int
	StartedAt time.Time
}

// Key constants for conversation data map
const (
	KeyIOSUrl     = "ios_url"
	KeyAndroidUrl = "android_url"
	KeyDefaultUrl = "default_url"
)

// ConversationManager handles user conversation states
type ConversationManager struct {
	states map[int64]*ConversationState
	mu     sync.RWMutex
	ttl    time.Duration
}

// NewConversationManager creates a new conversation manager
func NewConversationManager() *ConversationManager {
	cm := &ConversationManager{
		states: make(map[int64]*ConversationState),
		ttl:    10 * time.Minute, // Conversations expire after 10 minutes
	}
	go cm.cleanup()
	return cm
}

// GetState returns the current conversation state for a user
func (cm *ConversationManager) GetState(userID int64) *ConversationState {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.states[userID]
}

// SetState sets the conversation state for a user
func (cm *ConversationManager) SetState(userID int64, state *ConversationState) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.states[userID] = state
}

// ClearState removes the conversation state for a user
func (cm *ConversationManager) ClearState(userID int64) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	delete(cm.states, userID)
}

// IsInConversation checks if user is in an active conversation
func (cm *ConversationManager) IsInConversation(userID int64) bool {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	state, exists := cm.states[userID]
	return exists && state != nil && state.Step != StepNone
}

// IsSmartLinkStep checks if the step is part of SmartLink builder
func IsSmartLinkStep(step ConversationStep) bool {
	return step >= StepSmartLinkIOS && step <= StepSmartLinkConfirm
}

// cleanup periodically removes expired conversations
func (cm *ConversationManager) cleanup() {
	ticker := time.NewTicker(1 * time.Minute)
	for range ticker.C {
		cm.mu.Lock()
		now := time.Now()
		for userID, state := range cm.states {
			if now.Sub(state.StartedAt) > cm.ttl {
				delete(cm.states, userID)
			}
		}
		cm.mu.Unlock()
	}
}
