# Agora Conversational AI Go Quickstart

## Gemini cascade on the v3 API

This recipe uses the published Agora Agents SDK for Go **v3.0.0**
(`github.com/AgoraIO/agora-agents-go/v3`). It starts ephemeral v3 sessions at
`https://agents.api.agora.io`; the region is optional and defaults to global.
The pipeline is GeminiSTT `gemini-3.5-transcribe-live` → Gemini `gemini-3.6-flash`
→ Gemini 3.8 Flash TTS, all generally available on v3 with bring-your-own-key.
All three stages use server-only `GOOGLE_API_KEY`, sent as a BYOK credential.
No `agora-feature` header or preview endpoint is involved. The v2 version of this
recipe lives on the [`v2` branch](../../tree/v2).

Set these optional values in `server/.env.local`:

```dotenv
GEMINI_TTS_MODEL=gemini-3.8-flash-tts
GEMINI_TTS_VOICE=Puck
GEMINI_TTS_STYLE="warm and reassuring"
```

Use `GEMINI_TTS_MODEL=gemini-3.8-flash-tts` and restart the backend after configuration changes.
SDK dependencies are pinned to v3.0.0; no sibling SDK checkout is required.

Build and run a real-time voice agent with **GeminiSTT**, Gemini 3.6, and Gemini TTS.

The project includes a Next.js web client and a Go backend. The browser connects to Agora RTC and RTM, while the backend creates and manages the Conversational AI agent session.

## Pipeline

```text
Microphone -> GeminiSTT -> Gemini 3.6 LLM -> Gemini TTS -> Browser
```

The backend uses the Agora Agents SDK v3.0.0 for Go. Gemini ASR, Gemini LLM, and Gemini TTS use the same server-only Google API key.

## Prerequisites

- Go 1.23 or newer
- Node.js and [pnpm](https://pnpm.io/installation)
- [Agora CLI](https://www.npmjs.com/package/agoraio-cli)
- An Agora project with Conversational AI access enabled
- A Google API key with access to Gemini

## Quickstart

### 1. Clone the repository

```bash
git clone https://github.com/AgoraIO-Community/Gemini-Agora-Voice-Agents-Go.git
cd Gemini-Agora-Voice-Agents-Go
```

### 2. Install and sign in to the Agora CLI

Skip installation if `agora` is already available on your path.

```bash
curl -fsSL https://raw.githubusercontent.com/AgoraIO/cli/main/install.sh | sh -s -- --add-to-path
agora login
```

Select the Agora project to use for this checkout:

```bash
agora project use <project-id-or-name>
```

### 3. Create the local environment

Install the Go and frontend dependencies and create `server/.env.local` from the example:

```bash
make setup
```

Write the Agora App ID and App Certificate from the selected Agora project:

```bash
agora project env write server/.env.local
```

Open `server/.env.local` and add your Google API key:

```env
GOOGLE_API_KEY=your_google_api_key
```

Keep `server/.env.local` private. It is ignored by Git and is never sent to the browser.

### 4. Run the application

Check the local configuration, then start the Go backend and Next.js client:

```bash
make doctor-local
make dev
```

Open [http://localhost:3000](http://localhost:3000) and select **Start conversation**.

The services run at:

| Service | URL |
| --- | --- |
| Web client | [http://localhost:3000](http://localhost:3000) |
| Go backend | [http://localhost:8000](http://localhost:8000) |

## Configuration

The Go server reads configuration from `server/.env.local`.

| Variable | Required | Description |
| --- | :---: | --- |
| `AGORA_APP_ID` | Yes | Agora project App ID. |
| `AGORA_APP_CERTIFICATE` | Yes | Server-only certificate used to create RTC and RTM tokens. |
| `GOOGLE_API_KEY` | Yes | Google API key used by GeminiSTT, Gemini 3.6, and Gemini TTS. |
| `AGENT_GREETING` | No | Overrides the default opening message. |
| `GEMINI_TTS_MODEL` | No | TTS model; defaults to `gemini-3.8-flash-tts`. |
| `GEMINI_TTS_VOICE` | No | Default Gemini TTS voice; defaults to `Puck`. |
| `GEMINI_TTS_STYLE` | No | Optional description of the speaking style. |
| `PORT` | No | Go backend port. Defaults to `8000`. |

The source template is [`server/.env.example`](server/.env.example).

## Voice selection and cues

Choose from all 30 Gemini voices before starting; Puck is the default. The selected
voice applies to that session. API callers that omit `ttsVoice` use
`GEMINI_TTS_VOICE` or Puck. End the conversation to choose another voice.

The prompt describes the Gemini ASR/LLM/TTS pipeline and selected voice and model.
It permits occasional performance cues. The transcript view hides known cues in
agent messages, including incomplete streamed cues; raw transcript events and TTS
input stay unchanged. The **Show cues** toggle displays cues in the transcript.
Cues are written in square brackets, such as `[laugh]` and `[short pause]`; the v3 API does not accept angle-bracket tags in instructions. Streaming cue interpretation by the TTS has not been verified.

The agent introduces itself as **Gemini** in the prompt and default greeting.

## How it works

1. The browser requests a channel, UID, and RTC/RTM token from the Go backend.
2. The browser joins Agora RTC and RTM and publishes microphone audio.
3. The backend starts an ephemeral v3 agent session in the channel.
4. GeminiSTT transcribes the user, Gemini 3.6 generates the response, and Gemini TTS produces the agent audio.
5. Transcript and agent state are delivered to the browser over RTM. v3 sessions do not deliver agent metrics or error events, so the pipeline latency panel stays empty.

The browser uses stable `/api/*` paths. In local development, Next.js rewrites those requests to the Go backend through `AGENT_BACKEND_URL`.

## Commands

```bash
make setup          # Install dependencies and create server/.env.local
make doctor-local   # Check Go, dependencies, and required environment variables
make dev            # Run the Go backend and Next.js client
make backend        # Run only the Go backend
make frontend       # Run only the Next.js client
make fmt            # Format Go source
make test           # Run Go tests
make verify         # Run the verification suite
make clean          # Remove generated build artifacts
```

## Troubleshooting

### The agent does not join

Run `make doctor-local` and confirm that `AGORA_APP_ID`, `AGORA_APP_CERTIFICATE`, and `GOOGLE_API_KEY` are non-empty. Also confirm that the selected Agora project has Conversational AI access enabled.

### The browser cannot reach the backend

Confirm that the Go service is listening on port `8000`. When running the frontend separately, set:

```bash
cd client
AGENT_BACKEND_URL=http://localhost:8000 pnpm dev
```

### No transcript or audio appears

Check the browser console for the agent connection and confirm that microphone permission was granted. The pipeline panel displays the latest Gemini ASR, Gemini LLM, and Gemini TTS latency metrics when those events arrive.

## Project structure

```text
client/                  Next.js voice conversation UI
server/                  Go backend and Agora Agent Server SDK integration
server/.env.example      Safe configuration template
ARCHITECTURE.md          Runtime architecture and request flow
docs/ai/RECIPE.md        Implementation recipe and design constraints
```

## Documentation

- [Architecture](ARCHITECTURE.md)
- [Implementation recipe](docs/ai/RECIPE.md)
- [Server README](server/README.md)

## License

Released under the [MIT License](LICENSE).
