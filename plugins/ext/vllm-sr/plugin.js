// plugins/ext/vllm-sr/plugin.js — synchronous ESM, no import/async/await.
// vLLM-SR decision channel: OpenAI Chat Completions <-> /v1/systemone.

const UPSTREAM_PREFIX = "vllm-sr/";
const DEFAULT_BASE_URL = "https://decision.vllm-sr.ai";
const MODELS = [
  "d3-turbo",
  "d3",
  "d3-ultra",
  "d3-flash",
  "d3-mini",
  "d3-nano",
  "d3-lite",
  "d3-edge",
  "vela3-turbo",
  "vela3-flash",
  "mobius-1",
];
const MODEL_SET = {};
for (const model of MODELS) MODEL_SET[model] = true;

const STREAM_ERROR_MESSAGE =
  "vllm-sr is a decision channel: streaming is not supported, the upstream /v1/systemone endpoint returns a single JSON decision payload";
const MISSING_QUESTIONS_MESSAGE =
  'vllm-sr is a decision channel: the chat completions request body must include a "questions" object with at least one question (instructions only belong inside each question, not at the top level). Example: {"questions":{"decision":{"type":"choice","criteria":{"yes":"affirm","no":"negate"}}}}';
const INGRESS_MISSING_QUESTIONS_MESSAGE =
  'vllm-sr requires a non-empty "questions" object with at least one question (instructions belong inside each question, not at the top level)';

export const meta = {
  apiVersion: 1,
  key: "vllm-sr",
  name: { en: "vLLM-SR Decision", zh: "vLLM-SR 决策网关" },
  description: {
    en: "vLLM-SR decision models over OpenAI chat completions",
    zh: "通过 OpenAI chat 协议接入 vLLM-SR 决策模型",
  },
  version: "1.0.0",
  author: { name: "MiaoWu Local" },
  baseUrl: DEFAULT_BASE_URL,
  models: MODELS,
  relay: [
    {
      incoming_path: "/v1/chat/completions",
      upstream_path: "/v1/systemone",
      converter: "plugin",
      models: MODELS,
      default_enabled: true,
    },
  ],
  scope: { models: MODELS },
};

function contentToString(content) {
  if (typeof content === "string") return content;
  if (Array.isArray(content)) {
    let out = "";
    for (const part of content) {
      if (part && typeof part === "object" && part.type === "text" && typeof part.text === "string") {
        out += part.text;
      }
    }
    return out;
  }
  return "";
}

function usableQuestions(raw) {
  return raw !== null && typeof raw === "object" && !Array.isArray(raw) && Object.keys(raw).length > 0;
}

function normalizeBaseURL(base) {
  let value = typeof base === "string" && base.trim() !== "" ? base.trim() : DEFAULT_BASE_URL;
  while (value.endsWith("/")) value = value.slice(0, -1);
  if (value.endsWith("/v1")) value = value.slice(0, -3);
  while (value.endsWith("/")) value = value.slice(0, -1);
  return value;
}

function normalizeUpstreamModel(model) {
  const name = typeof model === "string" ? model : "";
  return name.indexOf(UPSTREAM_PREFIX) === 0 ? name : UPSTREAM_PREFIX + name;
}

function baseModelName(model) {
  const name = typeof model === "string" ? model : "";
  const at = name.indexOf("@");
  return at >= 0 ? name.slice(0, at) : name;
}

export function ingress(ctx, req) {
  if (!ctx || ctx.path !== "/v1/chat/completions") return { action: "continue" };
  const body = req && req.body && typeof req.body === "object" ? req.body : {};
  const model = baseModelName(typeof body.model === "string" ? body.model : ctx.model || "");
  if (!MODEL_SET[model]) return { action: "continue" };
  if (body.stream === true) {
    return { action: "reject", code: "vllm_sr_stream_unsupported", message: STREAM_ERROR_MESSAGE };
  }
  if (!usableQuestions(body.questions)) {
    return { action: "reject", code: "vllm_sr_questions_required", message: INGRESS_MISSING_QUESTIONS_MESSAGE };
  }
  return { action: "continue" };
}

export function convertRequest(ctx, req) {
  const body = req && req.body && typeof req.body === "object" ? req.body : {};
  if ((req && req.stream === true) || body.stream === true) {
    throw new Error(STREAM_ERROR_MESSAGE);
  }
  const questions = body.questions;
  if (!usableQuestions(questions)) {
    throw new Error(MISSING_QUESTIONS_MESSAGE);
  }
  const parts = [];
  const messages = Array.isArray(body.messages) ? body.messages : [];
  for (const message of messages) {
    if (!message || typeof message !== "object") continue;
    const role = typeof message.role === "string" ? message.role : "";
    parts.push(role + ": " + contentToString(message.content));
  }
  const rawModel = (req && typeof req.model === "string" && req.model) || (typeof body.model === "string" ? body.model : "");
  const payload = {
    model: normalizeUpstreamModel(rawModel),
    state: parts.join("\n"),
    questions: questions,
  };
  if (Object.prototype.hasOwnProperty.call(body, "images")) payload.images = body.images;
  if (Object.prototype.hasOwnProperty.call(body, "videos")) payload.videos = body.videos;

  return {
    url: normalizeBaseURL(ctx && ctx.baseUrl) + "/v1/systemone",
    body: payload,
    stream: false,
    headers: { "User-Agent": "NewAPI-vLLMSR-Adaptor/1.0" },
    state: { model: rawModel },
  };
}

function usageError(message) {
  return {
    error: {
      status: 502,
      message: message,
      type: "upstream_error",
      code: "bad_response_body",
    },
  };
}

function parseUsage(raw) {
  if (raw === undefined || raw === null) return { input: 0, output: 0 };
  if (typeof raw !== "object" || Array.isArray(raw)) return null;
  const input = raw.input_tokens;
  const output = raw.output_tokens;
  if (input !== undefined && (!Number.isInteger(input) || input < 0)) return null;
  if (output !== undefined && (!Number.isInteger(output) || output < 0)) return null;
  return {
    input: input === undefined ? 0 : input,
    output: output === undefined ? 0 : output,
  };
}

export function convertResponse(ctx, res) {
  const status = res && typeof res.status === "number" ? res.status : 0;
  if (status < 200 || status >= 300) {
    return {
      error: {
        status: status >= 400 && status <= 599 ? status : 502,
        message: "vllm-sr upstream returned status " + status,
        type: "upstream_error",
      },
    };
  }
  let raw;
  try {
    raw = JSON.parse(res && typeof res.body === "string" ? res.body : "");
  } catch (e) {
    return usageError("vllm-sr upstream returned non-JSON response");
  }
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
    return usageError("vllm-sr upstream returned non-JSON response");
  }
  if (raw.answers === undefined || raw.answers === null) {
    return usageError('vllm-sr upstream response is missing the "answers" object');
  }
  const usage = parseUsage(raw.usage);
  if (!usage) {
    return usageError("vllm-sr upstream returned malformed usage");
  }
  const now = utils.unixNow();
  const stateModel = ctx && ctx.state && typeof ctx.state.model === "string" ? ctx.state.model : "";
  return {
    body: {
      id: "vllmsr-" + now,
      object: "chat.completion",
      created: now,
      model: stateModel,
      choices: [
        {
          index: 0,
          message: { role: "assistant", content: JSON.stringify(raw.answers) },
          finish_reason: "stop",
        },
      ],
      usage: {
        prompt_tokens: usage.input,
        completion_tokens: usage.output,
        total_tokens: usage.input + usage.output,
      },
    },
    contentType: "application/json",
  };
}

export function convertStreamEvent() {
  return {
    error: {
      status: 502,
      message: "vllm-sr plugin does not accept upstream SSE streams",
      type: "upstream_error",
      code: "unsupported_stream",
    },
  };
}
