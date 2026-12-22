> **When to Read This:** Load this document when you are changing the agent's prompt, voice, VAD behavior, model selection, session options, or wiring a bring-your-own-key (BYOK) provider on the Go side.

# Managed Agent Config

## Where It Lives

All managed agent configuration is in `server/agent.go`. The browser sends `{ channelName, rtcUid, userUid }` to `POST /startAgent`, which calls `agentService.start(...)`. That function builds an SDK-driven agent and starts a session.

## The Agent Builder Chain

The v3 `NewAgoraClient` starts an ephemeral session at `https://agents.api.agora.io`. All three provider stages reuse `GOOGLE_API_KEY` as a BYOK credential; Gemini STT, LLM and TTS are Google-backed rather than Agora-managed. They are GA on v3, so no `agora-feature` header is sent.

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

## Session Options

`CreateSession` takes the session options struct. `session.Start(ctx)` is called separately and returns the session ID, which the backend returns as `agent_id`.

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

| Option            | Effect                                                                      |
| ----------------- | --------------------------------------------------------------------------- |
| `Channel`         | The RTC channel the agent joins.                                            |
| `AgentUID`        | UID the agent occupies; the backend returns this as `agent_uid` for the web client. |
| `RemoteUIDs`      | Restricts the agent to the requester's UID; prevents cross-channel sniping. |
| `IdleTimeout`     | Seconds of silence before the session ends.                                 |
| `MaxDuration`     | Hard ceiling on session length in seconds, mirrors the 1-hour token.        |
| `AudioScenario`   | Sent as `transport.audio_scenario`; `chorus` suits the web client.          |

v3 has no `DataChannel`, `EnableRtm`, `EnableMetrics`, or `EnableErrorMessage` switches. RTM is always on; agent metrics and error events are not delivered.

## Editing Each Surface

### Change the prompt

Edit the `agentPrompt` string constant at the top of `agent.go`. Keep it concise — long prompts amplify LLM latency. Do not use angle-bracket tags such as `<laugh>`; write performance cues in square brackets.

### Change the greeting

Set `AGENT_GREETING` in `server/.env.local`, or edit the fallback default in `newAgentService`.

### Change VAD

Edit the `TurnDetectionConfig` passed to `agentkit.WithTurnDetectionConfig`. v3 uses a flat struct: `SpeechThreshold`, `StartOfSpeech`, and `EndOfSpeech` sit directly on `TurnDetectionConfig`, and each boundary sets `Type: "vad"`. Tuning notes:

- `SpeechThreshold` — VAD activation sensitivity (0.0–1.0). Lower values trigger on quieter audio.
- `InterruptDurationMs` (on `StartOfSpeechConfig`) — minimum user speech before the agent yields. Lower = more responsive interruptions.
- `PrefixPaddingMs` (on `StartOfSpeechConfig`) — audio captured before VAD triggers; raise this if early phonemes are clipped.
- `SilenceDurationMs` (on `EndOfSpeechConfig`) — silence after speech before VAD ends the turn. Raise this for slow speakers.

### Swap STT / LLM / TTS

The defaults are `NewGeminiSTT` (`gemini-3.5-transcribe-live`), `NewGemini` (`gemini-3.6-flash`), and `NewGeminiTTS` (`gemini-3.8-flash-tts`, voice `Puck`). They all reuse `GOOGLE_API_KEY`. Replace a constructor only for an intentional provider change, and document any new credential in `server/.env.example`.

Gemini custom vocabulary and word timestamps are incompatible. Keep `WordTimestamp` explicitly set to a false pointer whenever `CustomVocabulary` is configured; the SDK panics during configuration if it is true.

### Session-Level Tuning

- Lower `IdleTimeout` (e.g. 15) for short demos. It is a pointer field (`&idleTimeout`).
- `MaxDuration` is in seconds; the SDK sends `lifecycle.max_duration_ms`.

## Response Contract

`startAgent` returns:

```json
{
  "code": 0,
  "msg": "success",
  "data": {
    "agent_id": "string",
    "channel_name": "string",
    "status": "started"
  }
}
```

The client stores `agent_id` in `agoraData` and later passes it to `/api/stopAgent`.

Stop is best-effort from the browser perspective: `LandingPage` catches and logs stop failures. On the server, `agentService.stop` removes the mutex-protected retained session and calls `session.Stop(ctx)`. If there is no retained session, or it fails, it stops by ID through `client.Sessions.Stop`; 404 and 409 `TaskNotRunning` / `TaskConflict` count as already stopped.

## Verification

`server/main_test.go` exercises:

- `newAgentService` env requirement (returns error when required Agora or Google credentials are missing).
- `generateConfig` UID generation behavior.
- `start` / `stop` validation behavior.

After editing `agent.go`, run `make fmt && make verify-backend`.

## Failure Modes

| Symptom                                              | Cause                                                                  |
| ---------------------------------------------------- | ---------------------------------------------------------------------- |
| `500 Service not properly configured`                | Missing `AGORA_APP_ID`, `AGORA_APP_CERTIFICATE`, or `GOOGLE_API_KEY` in `server/.env.local`. |
| Agent joins but never speaks                         | `GOOGLE_API_KEY` missing/invalid or GeminiTTS voice settings changed incorrectly. |
| Agent state stuck in `IDLE`                          | RTM subscribed before login.                                           |
| Metrics events missing                               | Expected: v3 sessions do not deliver agent metrics.                    |
| Assistant only says "Please wait a moment."          | The Gemini LLM call failed, for example a Google key without credits.  |
| Build fails: `unknown field`                         | SDK version mismatch; run `go mod tidy` and check `server/go.mod`.      |

## Parity With the Python Quickstart

The sibling [`agent-quickstart-python`](https://github.com/AgoraIO-Conversational-AI/agent-quickstart-python) repo builds the same provider pipeline in `server/src/agent.py`. When you change a shared agent field here:

- Mirror the change in the Python repo's `agent.py` if the field is part of the family-wide product surface (model, voice, VAD, session options, advanced features, parameters).
- Keep the field name identical wherever the SDK exposes it under the same name (e.g. `idle_timeout`, `max_duration`, `audio_scenario`).
- Cosmetic differences (snake_case Python vs CamelCase Go) are expected; semantic differences are not.

There is no automated cross-repo check today — review by diffing `server/agent.go` against `server/src/agent.py` before merging.

## See Also

- [Back to Architecture](../02_architecture.md)
- [Back to Workflows](../05_workflows.md)
- [Session Lifecycle](session_lifecycle.md)
