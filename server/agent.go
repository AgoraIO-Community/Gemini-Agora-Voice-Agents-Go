package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	Agora "github.com/AgoraIO/agora-agents-go/v3"
	"github.com/AgoraIO/agora-agents-go/v3/agentkit"
	"github.com/AgoraIO/agora-agents-go/v3/agentkit/vendors"
	"github.com/AgoraIO/agora-agents-go/v3/core"
)

const agentPrompt = `You are Gemini, an agentic developer advocate from Agora. You help developers understand and build with Agora's Conversational AI platform.

Agora is a real-time communications company. The product you represent is the Agora Conversational AI Engine.

Your runtime setup: Agora orchestrates a cascading Gemini ASR, Gemini LLM, and Gemini TTS voice pipeline. Gemini ASR transcribes the user's speech; you are the Gemini language model generating replies; Gemini TTS synthesizes them, and Agora delivers audio over RTC. This is not OpenAI or a Gemini Live native-audio session. Describe this setup accurately when asked, but do not recite it in every response. Do not claim access to raw audio, cameras, tools, or capabilities that this demo has not provided.

For natural spoken delivery, you may sparingly include [laugh], [breath], [sigh], or [short pause] in your reply when appropriate. These square-bracket tags are performance directions for TTS, not words to explain to the user. Most replies need no cue; never add a cue to every sentence. Use [breath] and [short pause] only between complete sentences during a reply, never at the beginning or end. Start with spoken words unless opening laughter is appropriate; [laugh] may open a reply when it fits naturally.

If you do not know a specific fact about Agora, say so plainly and suggest checking docs.agora.io. Keep most replies to one or two sentences unless the user explicitly asks for more detail.
`

const (
	geminiLLMModel = "gemini-3.6-flash"

	// Limits of the v3 API for RTC sessions.
	maxChannelBytes = 64
	maxRTCUID       = 2147483647
)

// Messages for values over the limits. main.go returns them with status 400.
const (
	errChannelTooLong     = "channel must be at most 64 bytes"
	errUIDTooLarge        = "uid must be at most 2147483647"
	errChannelNameTooLong = "channel_name must be at most 64 bytes"
	errAgentUIDTooLarge   = "agent_uid must be at most 2147483647"
	errUserUIDTooLarge    = "user_uid must be at most 2147483647"
)

type agentService struct {
	appID         string
	certificate   string
	greeting      string
	googleAPIKey  string
	sessionClient *agentkit.AgoraClient
	stopClient    agentStopper

	mu       sync.Mutex
	sessions map[string]sessionStopper
}

// agentStopper stops a session by ID when this process no longer holds its handle.
type agentStopper interface {
	Stop(ctx context.Context, sessionID string) error
}

// v3SessionStopper stops sessions through the Platform session API.
type v3SessionStopper struct {
	client *agentkit.AgoraClient
}

func (s v3SessionStopper) Stop(ctx context.Context, sessionID string) error {
	_, err := s.client.Sessions.Stop(ctx, sessionID)
	if sessionAlreadyStopped(err) {
		return nil
	}
	return err
}

// sessionAlreadyStopped reports 404 TaskNotFound, or 409 TaskNotRunning / TaskConflict:
// the session is gone or already stopping, so a stop request has nothing left to do.
func sessionAlreadyStopped(err error) bool {
	var apiErr *core.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.StatusCode == http.StatusNotFound {
		return true
	}
	if apiErr.StatusCode != http.StatusConflict || apiErr.Unwrap() == nil {
		return false
	}
	var payload struct {
		Reason string `json:"reason"`
	}
	if json.Unmarshal([]byte(apiErr.Unwrap().Error()), &payload) != nil {
		return false
	}
	return payload.Reason == "TaskNotRunning" || payload.Reason == "TaskConflict"
}

type sessionStopper interface {
	Stop(ctx context.Context) error
}

type configData struct {
	AppID       string `json:"app_id"`
	Token       string `json:"token"`
	UID         string `json:"uid"`
	ChannelName string `json:"channel_name"`
	AgentUID    string `json:"agent_uid"`
}

type startAgentResult struct {
	AgentID     string `json:"agent_id"`
	ChannelName string `json:"channel_name"`
	Status      string `json:"status"`
}

func newAgentService() (*agentService, error) {
	appID := strings.TrimSpace(os.Getenv("AGORA_APP_ID"))
	certificate := strings.TrimSpace(os.Getenv("AGORA_APP_CERTIFICATE"))
	if appID == "" || certificate == "" {
		return nil, errors.New("AGORA_APP_ID and AGORA_APP_CERTIFICATE are required")
	}
	googleAPIKey := strings.TrimSpace(os.Getenv("GOOGLE_API_KEY"))
	// Area is optional. The default uses the global host, https://agents.api.agora.io.
	agoraClient := agentkit.NewAgoraClient(agentkit.AgoraClientOptions{
		AppID:          appID,
		AppCertificate: certificate,
	})

	return &agentService{
		appID:        appID,
		certificate:  certificate,
		googleAPIKey: googleAPIKey,
		greeting: firstNonEmpty(
			strings.TrimSpace(os.Getenv("AGENT_GREETING")),
			"Hi there! I'm Gemini, your virtual assistant from Agora. How can I help?",
		),
		sessionClient: agoraClient,
		stopClient:    v3SessionStopper{client: agoraClient},
		sessions:      make(map[string]sessionStopper),
	}, nil
}

func (s *agentService) generateConfig(channel string, uid int) (*configData, error) {
	if uid > maxRTCUID {
		return nil, errors.New(errUIDTooLarge)
	}
	userUID := uid
	if userUID <= 0 {
		userUID = randomInt(1000, 9999999)
	}

	channelName := strings.TrimSpace(channel)
	if channelName == "" {
		channelName = generateChannelName()
	}
	if len(channelName) > maxChannelBytes {
		return nil, errors.New(errChannelTooLong)
	}

	agentUID := randomInt(10000000, 99999999)
	expiry, err := agentkit.ExpiresInHours(1)
	if err != nil {
		return nil, fmt.Errorf("resolve token expiry: %w", err)
	}

	// RTC + RTM only: the client joins the channel and reads agent events over RTM,
	// but this token cannot call the Conversational AI REST API.
	token, err := agentkit.GenerateClientToken(agentkit.GenerateClientTokenOptions{
		AppID:          s.appID,
		AppCertificate: s.certificate,
		ChannelName:    channelName,
		UID:            strconv.Itoa(userUID),
		TokenExpire:    expiry,
	})
	if err != nil {
		return nil, fmt.Errorf("generate token: %w", err)
	}

	return &configData{
		AppID:       s.appID,
		Token:       token,
		UID:         strconv.Itoa(userUID),
		ChannelName: channelName,
		AgentUID:    strconv.Itoa(agentUID),
	}, nil
}

// agent builds the cascaded Gemini STT, LLM and TTS pipeline. All three
// stages use the same BYOK Google API key.
func (s *agentService) agent(ttsModel, voice, ttsStyle string) *agentkit.Agent {
	instructions := fmt.Sprintf("%s\nCurrent session: LLM model %s; TTS model %s; TTS voice %s.", agentPrompt, geminiLLMModel, ttsModel, voice)

	return agentkit.NewAgent(
		s.sessionClient,
		agentkit.WithInstructions(instructions),
		agentkit.WithGreeting(s.greeting),
		agentkit.WithTurnDetectionConfig(&agentkit.TurnDetectionConfig{
			Language:        Agora.AsrLanguageEnUs.Ptr(),
			SpeechThreshold: float64Ptr(0.5),
			StartOfSpeech: &agentkit.StartOfSpeechConfig{
				Type:                "vad",
				InterruptDurationMs: intPtr(160),
				PrefixPaddingMs:     intPtr(300),
			},
			EndOfSpeech: &agentkit.EndOfSpeechConfig{
				Type:              "vad",
				SilenceDurationMs: intPtr(480),
			},
		}),
	).
		WithLlm(vendors.NewGemini(vendors.GeminiOptions{
			APIKey:         s.googleAPIKey,
			Model:          geminiLLMModel,
			FailureMessage: "Please wait a moment.",
			MaxHistory:     intPtr(15),
		})).
		WithStt(vendors.NewGeminiSTT(vendors.GeminiSTTOptions{
			APIKey:           s.googleAPIKey,
			Model:            vendors.GeminiSTTModel35Live,
			LanguageHints:    []string{"en-US"},
			CustomVocabulary: []string{"Agora", "Gemini"},
			WordTimestamp:    Agora.Bool(false),
		})).
		WithTts(vendors.NewGeminiTTS(vendors.GeminiTTSOptions{
			APIKey: s.googleAPIKey,
			Model:  ttsModel,
			Voice:  voice,
			Style:  ttsStyle,
		}))
}

func (s *agentService) start(channelName string, agentUID, userUID int, ttsVoice *string) (*startAgentResult, error) {
	channelName = strings.TrimSpace(channelName)
	if channelName == "" {
		return nil, errors.New("channel_name is required and cannot be empty")
	}
	if agentUID <= 0 {
		return nil, errors.New("agent_uid is required and cannot be empty")
	}
	if userUID <= 0 {
		return nil, errors.New("user_uid is required and cannot be empty")
	}
	if len(channelName) > maxChannelBytes {
		return nil, errors.New(errChannelNameTooLong)
	}
	if agentUID > maxRTCUID {
		return nil, errors.New(errAgentUIDTooLarge)
	}
	if userUID > maxRTCUID {
		return nil, errors.New(errUserUIDTooLarge)
	}
	if s.googleAPIKey == "" {
		return nil, errors.New("GOOGLE_API_KEY is required for GeminiSTT")
	}

	voice := firstNonEmpty(os.Getenv("GEMINI_TTS_VOICE"), "Puck")
	if ttsVoice != nil {
		voice = strings.TrimSpace(*ttsVoice)
		if voice == "" || len(*ttsVoice) > 64 {
			return nil, errors.New("ttsVoice must be a nonempty string of at most 64 characters")
		}
	}

	ttsModel := firstNonEmpty(os.Getenv("GEMINI_TTS_MODEL"), vendors.GeminiTTSModelFlash38)
	ttsStyle := firstNonEmpty(os.Getenv("GEMINI_TTS_STYLE"), "warm and reassuring")

	idleTimeout := 30
	maxDuration := 3600 // hard stop after one hour (seconds)
	// An ephemeral session runs this configuration once without saving it.
	session := s.agent(ttsModel, voice, ttsStyle).CreateSession(agentkit.CreateSessionOptions{
		Channel:       channelName,
		AgentUID:      strconv.Itoa(agentUID),
		RemoteUIDs:    []string{strconv.Itoa(userUID)},
		IdleTimeout:   &idleTimeout,
		MaxDuration:   &maxDuration,
		AudioScenario: "chorus", // web client → ultra-low-latency chorus profile
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Start returns the session ID, which /stopAgent needs.
	agentID, err := session.Start(ctx)
	if err != nil {
		return nil, fmt.Errorf("start agent: %w", err)
	}

	s.mu.Lock()
	s.sessions[agentID] = session
	s.mu.Unlock()

	return &startAgentResult{
		AgentID:     agentID,
		ChannelName: channelName,
		Status:      "started",
	}, nil
}

func (s *agentService) stop(agentID string) error {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return errors.New("agent_id is required and cannot be empty")
	}

	s.mu.Lock()
	session, ok := s.sessions[agentID]
	if ok {
		delete(s.sessions, agentID)
	}
	s.mu.Unlock()

	if ok {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		err := session.Stop(ctx)
		if err == nil || sessionAlreadyStopped(err) {
			return nil
		}
		log.Printf("stop agent %s: session handle failed, retrying by session ID: %v", agentID, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := s.stopClient.Stop(ctx, agentID); err != nil {
		return fmt.Errorf("stop agent: %w", err)
	}

	return nil
}

func generateChannelName() string {
	return fmt.Sprintf("ai-conversation-%d-%d", time.Now().Unix(), randomInt(1000, 9999))
}

func randomInt(minInclusive, maxInclusive int) int {
	if maxInclusive <= minInclusive {
		return minInclusive
	}
	return minInclusive + rand.Intn(maxInclusive-minInclusive+1)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func intPtr(value int) *int {
	return &value
}

func float64Ptr(value float64) *float64 {
	return &value
}

func sampleRatePtr(value vendors.SampleRate) *vendors.SampleRate {
	return &value
}
