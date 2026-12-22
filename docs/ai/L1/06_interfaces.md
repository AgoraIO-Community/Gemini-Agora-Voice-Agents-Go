# 06 Interfaces

> Boundary contracts: Gin routes, Next rewrites, environment variables, and managed agent payload.

## Go Backend Routes

`server/main.go` registers these on a Gin router:

| Path           | Method | Request                                                         | Success (200)                                                                                | Errors                                                  |
| -------------- | ------ | --------------------------------------------------------------- | -------------------------------------------------------------------------------------------- | ------------------------------------------------------- |
| `/get_config`  | GET    | Query: optional `channel`, optional `uid`                       | `{ "code": 0, "msg": "success", "data": { app_id, token, uid, channel_name, agent_uid } }`   | `400` invalid uid; `500` `service == nil`; `toHTTPError` |
| `/startAgent`  | POST   | JSON `{ channelName, rtcUid, userUid }` (`startAgentRequest`)   | `{ "code": 0, "msg": "success", "data": { agent_id, channel_name, status } }`                | `400` invalid JSON or validation error; `500` other service errors |
| `/stopAgent`   | POST   | JSON `{ agentId }` (`stopAgentRequest`)                          | `{ "code": 0, "msg": "success" }`                                                            | `400` invalid JSON or validation error; `500` other service errors |

All routes go through `cors.New(...)` with `AllowAllOrigins: true` and methods `GET`/`POST`/`OPTIONS`.

`generateConfig` treats missing, zero, and negative UIDs as "generate a random user UID" and returns the generated value. This keeps the single RTC+RTM token usable for RTM, where `0` is not a valid login subject.

Error responses use `{ "detail": "..." }`, not the success envelope.

## Next.js Rewrites

`client/next.config.ts` registers these only when `AGENT_BACKEND_URL` is set:

| Source              | Destination                                  |
| ------------------- | -------------------------------------------- |
| `/api/get_config`   | `${AGENT_BACKEND_URL}/get_config`             |
| `/api/startAgent`   | `${AGENT_BACKEND_URL}/startAgent`             |
| `/api/stopAgent`    | `${AGENT_BACKEND_URL}/stopAgent`              |

`verify-api-contracts.ts` asserts that no `client/app/api/**/route.ts` files exist. Adding one would create a competing handler in front of the rewrite — don't.

## Environment Variables

| Scope                | Variable                                  |
| -------------------- | ----------------------------------------- |
| Go server (required) | `AGORA_APP_ID`, `AGORA_APP_CERTIFICATE`, `GOOGLE_API_KEY` |
| Go server (optional) | `AGENT_GREETING`, `PORT`                  |
| Next build           | `AGENT_BACKEND_URL`                       |
| Browser              | `NEXT_PUBLIC_AGENT_UID` (optional override) |

`GOOGLE_API_KEY` is reused by GeminiSTT, Gemini `gemini-3.6-flash`, and GeminiTTS; no additional default-provider env vars are needed. Sessions start through standard `NewAgoraClient`.

`AGENT_BACKEND_URL` is a Next **server**-time env var (used inside `next.config.ts`), not a `NEXT_PUBLIC_*` value — do not prefix it.

## Token Shape

`generateConfig` returns:

```json
{
  "app_id": "string",
  "token": "string",                // built by agentkit.GenerateClientToken
  "uid": "string",                  // serialized number
  "channel_name": "string",
  "agent_uid": "string"
}
```

Token expiry is `agentkit.ExpiresInHours(1)`. The same token grants RTC and RTM privileges.

## Managed Agent Payload

The Go server does not POST a hand-written JSON payload to Agora — it uses the SDK builder chain in `server/agent.go`:

```go
agent := agentkit.NewAgent(
    s.sessionClient,
    agentkit.WithInstructions(instructions), // agentPrompt + current model and voice
    agentkit.WithGreeting(s.greeting),
    agentkit.WithTurnDetectionConfig(&agentkit.TurnDetectionConfig{
        Language:        Agora.AsrLanguageEnUs.Ptr(),
        SpeechThreshold: float64Ptr(0.5),
        StartOfSpeech: &agentkit.StartOfSpeechConfig{
            Type: "vad", InterruptDurationMs: intPtr(160), PrefixPaddingMs: intPtr(300),
        },
        EndOfSpeech: &agentkit.EndOfSpeechConfig{Type: "vad", SilenceDurationMs: intPtr(480)},
    }),
).
    WithLlm(vendors.NewGemini(vendors.GeminiOptions{
        APIKey: s.googleAPIKey, Model: "gemini-3.6-flash",
        FailureMessage: "Please wait a moment.", MaxHistory: intPtr(15),
    })).
    WithStt(vendors.NewGeminiSTT(vendors.GeminiSTTOptions{
        APIKey: s.googleAPIKey, Model: vendors.GeminiSTTModel35Live,
        LanguageHints: []string{"en-US"},
        CustomVocabulary: []string{"Agora", "Gemini"},
        WordTimestamp: Agora.Bool(false),
    })).
    WithTts(vendors.NewGeminiTTS(vendors.GeminiTTSOptions{
        APIKey: s.googleAPIKey, Model: "gemini-3.8-flash-tts",
        Voice: "Puck", Style: "warm and reassuring",
    }))
```

```go
session := agent.CreateSession(agentkit.CreateSessionOptions{
    Channel:       channelName,
    AgentUID:      strconv.Itoa(agentUID),
    RemoteUIDs:    []string{strconv.Itoa(userUID)},
    IdleTimeout:   &idleTimeout, // 30
    MaxDuration:   &maxDuration, // 3600 seconds
    AudioScenario: "chorus",
})

sessionID, err := session.Start(ctx) // returned to the browser as agent_id
```

## RTM Event Shapes (Client-Side)

`AgoraVoiceAI` emits the same toolkit events as the Next.js quickstart:

- `TRANSCRIPT_UPDATED` — `{ uid, text, status, timestamp }[]`
- `AGENT_STATE_CHANGED` — `AgentState`
- `AGENT_METRICS` — `{ type, name, value, timestamp }` (not delivered on v3 sessions)
- `MESSAGE_ERROR` — `{ module, code, message, send_ts }` (not delivered on v3 sessions)
- `MESSAGE_SAL_STATUS` — `{ status, timestamp }`
- `AGENT_ERROR` — SDK error info

`ConversationComponent.tsx` also attaches a raw RTM `message` listener as a fallback for the same `message.error` / `message.sal_status` JSON payloads.

## Internal Types

| Type                          | Lives in                                       | Notes                                            |
| ----------------------------- | ---------------------------------------------- | ------------------------------------------------ |
| `startAgentRequest`           | `server/main.go`                               | `channelName`, `rtcUid`, `userUid`               |
| `stopAgentRequest`            | `server/main.go`                               | `agentId`                                        |
| `configData`                  | `server/agent.go`                              | snake_case JSON tags                              |
| `startAgentResult`            | `server/agent.go`                              | `agent_id`, `channel_name`, `status`             |
| `AgoraTokenData`              | `client/src/types/conversation.ts`             | Used by `LandingPage` + `ConversationComponent`  |
| `AgoraRenewalTokens`          | `client/src/types/conversation.ts`             | Renewal handler payload                          |
| `ConversationComponentProps`  | `client/src/types/conversation.ts`             | Includes RTM client + data                        |

## Related Deep Dives

- [Managed Agent Config](L2/managed_agent_config.md) — Detailed field reference.
- [Verification Scripts](L2/verification_scripts.md) — How the contracts above are enforced in CI.

Optional server-only TTS controls: `GEMINI_TTS_MODEL`, `GEMINI_TTS_VOICE`, `GEMINI_TTS_STYLE`. Defaults: `gemini-3.8-flash-tts`, `Puck`, `warm and reassuring`.
