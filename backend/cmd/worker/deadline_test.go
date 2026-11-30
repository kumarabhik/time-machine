package main

import (
	"testing"
	"time"
)

// DEC-064 (ERR-059): Groq's limit for openai/gpt-oss-120b on this account is 8,000 tokens per
// minute, so a 429 asks for a wait of up to one minute. One agent call must fit that wait plus a
// slow request (RES-093: 7.3 s), and must stay well inside the 12-minute investigation cap.
func TestAgentDeadlineFitsOneRateLimitWait(t *testing.T) {
	const longestWait, slowRequest = time.Minute, 15 * time.Second
	if agentDeadline < longestWait+slowRequest {
		t.Errorf("agent deadline %s cannot fit a %s rate-limit wait plus a %s request", agentDeadline, longestWait, slowRequest)
	}
	if agentDeadline > 3*time.Minute {
		t.Errorf("agent deadline %s is too large a share of the 12-minute cap", agentDeadline)
	}
}
