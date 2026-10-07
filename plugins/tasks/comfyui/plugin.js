// Local ComfyUI task plugin: music (YuE2), video (MiniMax H3), image (SD1.5).
// Each request submits a pre-verified workflow to POST /prompt and the task is
// polled against GET /history/<prompt_id>. ComfyUI performs no authentication,
// so submit and poll requests carry no Authorization header.
const MUSIC_MODEL = "comfyui-yue2";
const VIDEO_MODEL = "comfyui-minimax-h3";
const IMAGE_MODEL = "comfyui-image";

const MUSIC_MIN_DURATION = 1;
const MUSIC_MAX_DURATION = 600;
const MUSIC_DEFAULT_DURATION = 60;
const VIDEO_MIN_SECONDS = 1;
const VIDEO_MAX_SECONDS = 20;
const VIDEO_DEFAULT_SECONDS = 5;
const MIN_IMAGE_EDGE = 256;
const MAX_IMAGE_EDGE = 1280;
const IMAGE_SIZE_STEP = 16;
const MAX_SEED = 2147483647;
const DEFAULT_VIDEO_SIZE = "832x480";
const DEFAULT_VIDEO_WIDTH = 832;
const DEFAULT_VIDEO_HEIGHT = 480;
const DEFAULT_IMAGE_SIZE = "512x768";
const ERROR_REASON_MAX_CHARS = 300;
const MUSIC_PREFIX = "newapi/music-";
const VIDEO_PREFIX = "newapi/video-";
const IMAGE_PREFIX = "newapi/image-";
const CLIENT_ID_PREFIX = "newapi-";

const YUE2_USAGE_SCHEMA = {
  clips: {
    type: "number",
    unit: "count",
    description: { en: "Song generation unit price", zh: "生成歌曲单价" },
  },
};

const H3_USAGE_SCHEMA = {
  seconds: {
    type: "number",
    unit: "second",
    description: { en: "Video generation unit price", zh: "视频生成单价" },
  },
};

const IMAGE_USAGE_SCHEMA = {
  image_count: {
    type: "number",
    unit: "count",
    unitLabel: { en: "image", zh: "张" },
    description: { en: "Image generation unit price", zh: "图片生成单价" },
  },
};

// Union fallback for a channel alias that resolves to more than one model.
const COMBO_USAGE_SCHEMA = Object.assign({}, YUE2_USAGE_SCHEMA, H3_USAGE_SCHEMA, IMAGE_USAGE_SCHEMA);

// Video resolution presets accepted by MiniMaxH3Easy; "custom" takes the
// explicit width/height from the size field.
const VIDEO_RESOLUTIONS = [
  "360P", "416P", "480P", "540P", "640P", "720P", "768P", "832P", "928P", "1024P", "1080P", "custom",
];

export const meta = {
  apiVersion: 1,
  key: "comfyui",
  name: "ComfyUI",
  icon: "text",
  description: {
    en: "Local ComfyUI audio, video, and image generation",
    zh: "本地 ComfyUI 音频、视频与图像生成",
  },
  version: "1.0.1",
  author: { name: "QuantumNous" },
  // No default baseUrl: the administrator must set the channel Base URL
  // explicitly. A loopback default would silently point at the gateway host
  // itself when ComfyUI actually runs on another server.
  models: [MUSIC_MODEL, VIDEO_MODEL, IMAGE_MODEL],
  fetchMode: "per_task",
  usageSchema: COMBO_USAGE_SCHEMA,
  usageProfiles: [
    {
      models: [MUSIC_MODEL],
      schema: YUE2_USAGE_SCHEMA,
      examples: [{ label: "yue2 · 1 song", facts: { clips: 1 } }],
    },
    {
      models: [VIDEO_MODEL],
      schema: H3_USAGE_SCHEMA,
      examples: [
        { label: "h3 · 5s", facts: { seconds: 5 } },
        { label: "h3 · 20s", facts: { seconds: 20 } },
      ],
    },
    {
      models: [IMAGE_MODEL],
      schema: IMAGE_USAGE_SCHEMA,
      examples: [{ label: "image · 1 张", facts: { image_count: 1 } }],
    },
  ],
  routes: [
    {
      method: "POST",
      path: "/comfyui/v1/music",
      type: "submit",
      decode: "decodeMusicSubmit",
      render: "renderMusicCreated",
      models: [MUSIC_MODEL],
    },
    { method: "GET", path: "/comfyui/v1/music/:task_id", type: "query", render: "renderMusicTask" },
    {
      method: "POST",
      path: "/comfyui/v1/image",
      type: "submit",
      decode: "decodeImageSubmit",
      render: "renderImageCreated",
      models: [IMAGE_MODEL],
    },
    { method: "GET", path: "/comfyui/v1/image/:task_id", type: "query", render: "renderImageTask" },
  ],
  // Only openai_video is claimed. The host's openai_image render contract
  // expects data[].url entries to be complete upstream URLs (for example CDN
  // links); ComfyUI history exposes only file names, so a render hook cannot
  // build a reachable URL for the client or the host's b64_json downloader.
  // Image deliverables therefore flow through the native /comfyui/v1/image
  // routes and the host artifact endpoints (listArtifacts / buildContentRequest),
  // which already serve ComfyUI files.
  protocols: ["openai_video"],
};

// The three workflows were verified against ComfyUI 0.38.0 (see
// .local-run/comfyui-recon/report.md). Values are kept verbatim; each request
// replaces only the exposed parameter slots on fresh copies of the nodes.
const MUSIC_WORKFLOW = {
  "1": {
    class_type: "CheckpointLoaderSimple",
    inputs: { ckpt_name: "yue2_3b_bf16.safetensors" },
  },
  "2": {
    class_type: "YuE2GenerateMusic",
    inputs: {
      clip: ["1", 1],
      style: "a warm lo-fi hip hop beat, soft vinyl crackle, mellow piano and gentle bass",
      lyrics:
        "[Verse]\nRain falls on empty streets\nLights flicker in the dark\nI keep walking through the night\nChasing faded sparks\n\n[Chorus]\nStay with me tonight\nTill the morning light\nEvery whisper in the breeze\nBrings me back to you",
      abc: "",
      seed: 42,
      mode: "full",
      max_duration: 60.0,
      temperature: 1.0,
      top_p: 0.95,
      top_k: 100,
      repetition_penalty: 1.2,
      cfg_scale: 1.0,
    },
  },
  "3": {
    class_type: "ConditioningZeroOut",
    inputs: { conditioning: ["2", 0] },
  },
  "4": {
    class_type: "EmptyYuE2LatentAudio",
    inputs: { seconds: ["2", 1], batch_size: 1 },
  },
  "5": {
    class_type: "KSampler",
    inputs: {
      model: ["1", 0],
      seed: 42,
      steps: 24,
      cfg: 1.0,
      sampler_name: "euler",
      scheduler: "simple",
      positive: ["2", 0],
      negative: ["3", 0],
      latent_image: ["4", 0],
      denoise: 1,
    },
  },
  "6": {
    class_type: "VAEDecodeAudio",
    inputs: { samples: ["5", 0], vae: ["1", 2] },
  },
  "7": {
    class_type: "SaveAudioMP3",
    inputs: { audio: ["6", 0], filename_prefix: "recon/music", quality: "128k" },
  },
};

const VIDEO_WORKFLOW = {
  "1": {
    class_type: "MiniMaxH3EasyLoader",
    inputs: {
      fl2va_model: "fastvideo_fasth3_8step_v2_pruned_int8_convrot.safetensors",
      ref2va_model: "无",
      text_encoder: "qwen3vl_32b_minimax_h3_nvfp4_awq.safetensors",
      video_vae: "minimax_h3_video_vae_fp16.safetensors",
      audio_vae: "minimax_h3_audio_vae_fp32.safetensors",
    },
  },
  "2": {
    class_type: "MiniMaxH3Easy",
    inputs: {
      h3_bundle: ["1", 0],
      mode: "image",
      prompt: "A lone astronaut walking through a neon-lit rainy city street at night, cinematic, moody lighting",
      resolution: "custom",
      aspect_ratio: "16:9",
      width: 832,
      height: 480,
      seconds: 5.0,
      advanced: false,
      fps: 24.0,
      keyframe_role: "first",
      ref_image_size: "1k",
      reference_mention_mode: "index",
      prompt_optimizer_settings: false,
      prompt_optimizer_scene_guide: "none",
    },
  },
  "3": {
    class_type: "MiniMaxH3EasyOutput",
    inputs: { h3_context: ["2", 1] },
  },
  "4": {
    class_type: "RandomNoise",
    inputs: { noise_seed: 11 },
  },
  "5": {
    class_type: "BasicGuider",
    inputs: { model: ["2", 0], conditioning: ["3", 0] },
  },
  "6": {
    class_type: "BasicScheduler",
    inputs: { model: ["2", 0], scheduler: "simple", steps: 8, denoise: 1.0 },
  },
  "7": {
    class_type: "KSamplerSelect",
    inputs: { sampler_name: "euler" },
  },
  "8": {
    class_type: "SamplerCustomAdvanced",
    inputs: { noise: ["4", 0], guider: ["5", 0], sampler: ["7", 0], sigmas: ["6", 0], latent_image: ["3", 1] },
  },
  "9": {
    class_type: "VAEDecode",
    inputs: { samples: ["8", 0], vae: ["3", 2] },
  },
  "10": {
    class_type: "VAEDecodeAudio",
    inputs: { samples: ["8", 0], vae: ["3", 3] },
  },
  "11": {
    class_type: "CreateVideo",
    inputs: { images: ["9", 0], audio: ["10", 0], fps: ["3", 4], codec: "none" },
  },
  "12": {
    class_type: "SaveVideo",
    inputs: { video: ["11", 0], filename_prefix: "recon/video", format: "auto", codec: "auto" },
  },
};

const IMAGE_WORKFLOW = {
  "1": {
    class_type: "CheckpointLoaderSimple",
    inputs: { ckpt_name: "SD1.5\\majicmixRealistic_v7.safetensors" },
  },
  "2": {
    class_type: "CLIPTextEncode",
    inputs: { text: "portrait photo of a young woman, golden hour, soft light, 85mm, photorealistic, detailed face", clip: ["1", 1] },
  },
  "3": {
    class_type: "CLIPTextEncode",
    inputs: { text: "blurry, low quality, cartoon, painting", clip: ["1", 1] },
  },
  "4": {
    class_type: "EmptyLatentImage",
    inputs: { width: 512, height: 768, batch_size: 1 },
  },
  "5": {
    class_type: "KSampler",
    inputs: {
      model: ["1", 0],
      seed: 7,
      steps: 20,
      cfg: 7.0,
      sampler_name: "euler",
      scheduler: "normal",
      positive: ["2", 0],
      negative: ["3", 0],
      latent_image: ["4", 0],
      denoise: 1,
    },
  },
  "6": {
    class_type: "VAEDecode",
    inputs: { samples: ["5", 0], vae: ["1", 2] },
  },
  "7": {
    class_type: "SaveImage",
    inputs: { images: ["6", 0], filename_prefix: "recon/image" },
  },
};

function trimmed(value) {
  return String(value || "").trim();
}

// ComfyUI INT seeds accept the same 0..2^31-1 range used by the relay.
function randomSeed() {
  return Math.floor(Math.random() * (MAX_SEED + 1));
}

function validatedSeed(raw) {
  const seed = Number(raw);
  if (!Number.isInteger(seed) || seed < 0 || seed > MAX_SEED) {
    throw new Error("seed must be an integer between 0 and " + MAX_SEED);
  }
  return seed;
}

function musicMaxDuration(raw) {
  if (raw === undefined || raw === null || raw === "") return MUSIC_DEFAULT_DURATION;
  const duration = Number(raw);
  if (!Number.isFinite(duration) || duration < MUSIC_MIN_DURATION || duration > MUSIC_MAX_DURATION) {
    throw new Error("max_duration must be between " + MUSIC_MIN_DURATION + " and " + MUSIC_MAX_DURATION + " seconds");
  }
  return duration;
}

function videoSeconds(req) {
  const raw = req.seconds === undefined || req.seconds === null || req.seconds === "" ? VIDEO_DEFAULT_SECONDS : req.seconds;
  const seconds = Number(raw);
  if (!Number.isInteger(seconds) || seconds < VIDEO_MIN_SECONDS || seconds > VIDEO_MAX_SECONDS) {
    throw new Error("seconds must be an integer between " + VIDEO_MIN_SECONDS + " and " + VIDEO_MAX_SECONDS);
  }
  return seconds;
}

// Sizes are shared by the video and image workflows: "WxH" with both edges
// clamped and multiples of 16, the step EmptyLatentImage and MiniMaxH3Easy use.
function parseSize(raw) {
  const match = /^(\d+)\s*[x×]\s*(\d+)$/.exec(trimmed(raw));
  if (!match) throw new Error("size must be formatted as width x height, for example 832x480");
  const width = Number(match[1]);
  const height = Number(match[2]);
  if (
    !Number.isInteger(width) ||
    !Number.isInteger(height) ||
    width < MIN_IMAGE_EDGE ||
    width > MAX_IMAGE_EDGE ||
    height < MIN_IMAGE_EDGE ||
    height > MAX_IMAGE_EDGE
  ) {
    throw new Error("size dimensions must be integers between " + MIN_IMAGE_EDGE + " and " + MAX_IMAGE_EDGE);
  }
  if (width % IMAGE_SIZE_STEP !== 0 || height % IMAGE_SIZE_STEP !== 0) {
    throw new Error("size dimensions must be multiples of " + IMAGE_SIZE_STEP);
  }
  return { width: width, height: height };
}

function videoResolutionValue(req) {
  const raw = trimmed(req.resolution);
  if (!raw) return "custom";
  // "custom" is spelled lowercase in the enum and is case-insensitive on input.
  if (raw.toLowerCase() === "custom") return "custom";
  const resolution = raw.toUpperCase();
  if (!VIDEO_RESOLUTIONS.includes(resolution)) throw new Error("resolution must be one of " + VIDEO_RESOLUTIONS.join(", "));
  return resolution;
}

// A resolution preset overrides the requested size; only "custom" applies it.
function videoGeometry(req, resolution) {
  if (resolution !== "custom") return { width: DEFAULT_VIDEO_WIDTH, height: DEFAULT_VIDEO_HEIGHT };
  return parseSize(trimmed(req.size) || DEFAULT_VIDEO_SIZE);
}

// Workflow replacement constructs fresh node objects and never mutates the
// template constants above.
function buildMusicWorkflow(req) {
  const seed = req.seed === undefined || req.seed === null || req.seed === "" ? randomSeed() : validatedSeed(req.seed);
  const node2 = MUSIC_WORKFLOW["2"];
  const node5 = MUSIC_WORKFLOW["5"];
  const node7 = MUSIC_WORKFLOW["7"];
  return Object.assign({}, MUSIC_WORKFLOW, {
    "2": Object.assign({}, node2, {
      inputs: Object.assign({}, node2.inputs, {
        style: req.style,
        lyrics: req.lyrics,
        abc: req.abc === undefined ? "" : req.abc,
        max_duration: req.max_duration,
        seed: seed,
      }),
    }),
    // The sampler seed mirrors the generation seed so both stay in sync.
    "5": Object.assign({}, node5, { inputs: Object.assign({}, node5.inputs, { seed: seed }) }),
    "7": Object.assign({}, node7, {
      inputs: Object.assign({}, node7.inputs, { filename_prefix: MUSIC_PREFIX + utils.uuid() }),
    }),
  });
}

function buildVideoWorkflow(req) {
  const seconds = videoSeconds(req);
  const resolution = videoResolutionValue(req);
  const geometry = videoGeometry(req, resolution);
  const seed = req.seed === undefined || req.seed === null || req.seed === "" ? randomSeed() : validatedSeed(req.seed);
  const node2 = VIDEO_WORKFLOW["2"];
  const node4 = VIDEO_WORKFLOW["4"];
  const node12 = VIDEO_WORKFLOW["12"];
  return Object.assign({}, VIDEO_WORKFLOW, {
    "2": Object.assign({}, node2, {
      inputs: Object.assign({}, node2.inputs, {
        prompt: req.prompt,
        width: geometry.width,
        height: geometry.height,
        seconds: seconds,
        resolution: resolution,
      }),
    }),
    "4": Object.assign({}, node4, { inputs: Object.assign({}, node4.inputs, { noise_seed: seed }) }),
    // SaveVideo format/codec stay plain strings ("auto"); a dict makes
    // ComfyUI drop the parameter and fail with a missing-argument error.
    "12": Object.assign({}, node12, {
      inputs: Object.assign({}, node12.inputs, { filename_prefix: VIDEO_PREFIX + utils.uuid() }),
    }),
  });
}

function buildImageWorkflow(req) {
  const dims = parseSize(trimmed(req.size) || DEFAULT_IMAGE_SIZE);
  const seed = req.seed === undefined || req.seed === null || req.seed === "" ? randomSeed() : validatedSeed(req.seed);
  const node2 = IMAGE_WORKFLOW["2"];
  const node3 = IMAGE_WORKFLOW["3"];
  const node4 = IMAGE_WORKFLOW["4"];
  const node5 = IMAGE_WORKFLOW["5"];
  const node7 = IMAGE_WORKFLOW["7"];
  const negativePrompt = trimmed(req.negative_prompt);
  return Object.assign({}, IMAGE_WORKFLOW, {
    "2": Object.assign({}, node2, { inputs: Object.assign({}, node2.inputs, { text: req.prompt }) }),
    "3": Object.assign({}, node3, {
      inputs: Object.assign({}, node3.inputs, { text: negativePrompt ? negativePrompt : node3.inputs.text }),
    }),
    "4": Object.assign({}, node4, { inputs: Object.assign({}, node4.inputs, { width: dims.width, height: dims.height }) }),
    "5": Object.assign({}, node5, { inputs: Object.assign({}, node5.inputs, { seed: seed }) }),
    "7": Object.assign({}, node7, {
      inputs: Object.assign({}, node7.inputs, { filename_prefix: IMAGE_PREFIX + utils.uuid() }),
    }),
  });
}

// The billing and display identity is the canonical model when any identity
// is canonical; a channel-mapped alias falls back to the pinned origin model.
function canonicalModel(ctx) {
  const names = [ctx.upstreamModel, ctx.model, (ctx.requestBody || {}).model];
  for (const name of names) {
    const value = trimmed(name);
    if (value === MUSIC_MODEL || value === VIDEO_MODEL || value === IMAGE_MODEL) return value;
  }
  for (const name of names) {
    if (trimmed(name)) return trimmed(name);
  }
  return "";
}

function chosenModel(ctx, canonical) {
  const model = trimmed(ctx.model);
  if (!model) throw new Error("model is required");
  const upstream = trimmed(ctx.upstreamModel) || model;
  if (upstream !== canonical) throw new Error(canonical + " is required for this request");
  return model;
}

// Stock ComfyUI performs no authentication, so the header is omitted when the
// channel key is empty. When ComfyUI sits behind an authenticating reverse
// proxy on another server, the administrator fills the channel key and it
// travels as a Bearer credential on every submit, poll, and artifact request.
function comfyHeaders(ctx, extra) {
  const headers = Object.assign({}, extra);
  const key = trimmed(ctx.apiKey);
  if (key) headers.Authorization = "Bearer " + key;
  return headers;
}

export function buildSubmitRequest(ctx) {
  const req = ctx.requestBody || {};
  const model = canonicalModel(ctx);
  let workflow;
  if (model === MUSIC_MODEL) workflow = buildMusicWorkflow(req);
  else if (model === VIDEO_MODEL) workflow = buildVideoWorkflow(req);
  else if (model === IMAGE_MODEL) workflow = buildImageWorkflow(req);
  else throw new Error("unsupported ComfyUI model: " + model);
  return {
    url: ctx.baseUrl + "/prompt",
    method: "POST",
    headers: comfyHeaders(ctx, { "Content-Type": "application/json" }),
    body: { prompt: workflow, client_id: CLIENT_ID_PREFIX + utils.uuid() },
  };
}

export function parseSubmitResponse(ctx, resp) {
  const body = resp.body || {};
  const promptId = String(body.prompt_id || "").trim();
  if (!promptId) throw new Error("ComfyUI submit returned no prompt_id");
  return { taskId: promptId, taskData: { prompt_id: promptId } };
}

export function extractUsage(ctx) {
  if (ctx.usagePurpose === "billing_ratios") return null;
  const req = ctx.requestBody || {};
  const model = canonicalModel(ctx);
  if (model === MUSIC_MODEL) return { clips: 1 };
  if (model === VIDEO_MODEL) return { seconds: videoSeconds(req) };
  if (model === IMAGE_MODEL) return { image_count: 1 };
  return {};
}

export function buildQueryRequest(ctx) {
  return {
    url: ctx.baseUrl + "/history/" + encodeURIComponent(ctx.taskId),
    method: "GET",
    headers: comfyHeaders(ctx, { Accept: "application/json" }),
  };
}

// The history response is keyed by the prompt id; a single-key object is the
// history entry for the requested prompt.
function historyEntry(value) {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  if (Array.isArray(value.files)) return value;
  const keys = Object.keys(value);
  if (keys.length === 1) return value[keys[0]] || null;
  return null;
}

function historyFile(item, kind) {
  if (!item || typeof item !== "object" || Array.isArray(item)) return null;
  const filename = String(item.filename || "").trim();
  if (!filename) return null;
  const effectiveKind = kind || (item.animated === true || /\.(mp4|webm)$/i.test(filename) ? "video" : "image");
  return {
    filename: filename,
    subfolder: String(item.subfolder || "").trim(),
    type: String(item.type || "output").trim(),
    kind: effectiveKind,
    animated: item.animated === true,
  };
}

// SaveAudioMP3 reports its file under the node output's "audio" array while
// SaveImage and SaveVideo both report under "images"; SaveVideo marks video
// entries with animated: true.
function collectFilesFromHistory(data) {
  const entry = historyEntry(data);
  if (!entry) return [];
  const outputs = entry.outputs;
  if (!outputs || typeof outputs !== "object" || Array.isArray(outputs)) return [];
  const files = [];
  for (const nodeId of Object.keys(outputs)) {
    const output = outputs[nodeId];
    if (!output || typeof output !== "object" || Array.isArray(output)) continue;
    for (const item of Array.isArray(output.audio) ? output.audio : []) {
      const file = historyFile(item, "audio");
      if (file) files.push(file);
    }
    for (const item of Array.isArray(output.images) ? output.images : []) {
      const file = historyFile(item, null);
      if (file) files.push(file);
    }
  }
  return files;
}

export function parseTaskResult(ctx, body) {
  // An empty object means ComfyUI has not written the history entry yet: the
  // prompt is still queued or in its earliest execution phase.
  if (body && typeof body === "object" && !Array.isArray(body) && Object.keys(body).length === 0) {
    return { status: "IN_PROGRESS", progress: "30%" };
  }
  const entry = historyEntry(body);
  if (!entry || typeof entry !== "object" || Array.isArray(entry)) return { status: "UNKNOWN" };
  const status = entry.status || {};
  const statusString = String(status.status_str || "");
  if (statusString === "success") return { status: "SUCCESS", progress: "100%" };
  if (statusString === "error") {
    return { status: "FAILURE", progress: "100%", reason: executionErrorReason(entry.messages) };
  }
  return { status: "UNKNOWN", reason: "unrecognized status: " + statusString };
}

// The terminal error is the last execution_error message; messages are either
// [type, data] tuples or {type, data} objects.
function executionErrorData(message) {
  if (!message) return null;
  if (Array.isArray(message)) return message[0] === "execution_error" && message[1] ? message[1] : null;
  if (typeof message !== "object") return null;
  if (message.type === "execution_error") return message.data && typeof message.data === "object" ? message.data : message;
  return null;
}

function executionErrorReason(messages) {
  if (!Array.isArray(messages)) return "ComfyUI execution failed";
  for (let index = messages.length - 1; index >= 0; index--) {
    const data = executionErrorData(messages[index]);
    if (!data) continue;
    const nodeType = trimmed(data.node_type);
    const exceptionMessage = trimmed(data.exception_message);
    const detail = nodeType ? "[" + nodeType + "] " + exceptionMessage : exceptionMessage;
    return (detail || "ComfyUI execution failed").slice(0, ERROR_REASON_MAX_CHARS);
  }
  return "ComfyUI execution failed";
}

export function extractUsageOnComplete(task, taskResult, body) {
  // ComfyUI history exposes no billable fact beyond the submitted request
  // (no actual media duration or image count), so completion keeps the
  // submission reservation; a failed task settles to zero through the host's
  // ordinary refund chain.
  return null;
}

function fileKind(file) {
  if (file && (file.kind === "audio" || file.kind === "video" || file.kind === "image")) return file.kind;
  const name = String((file && file.filename) || "").toLowerCase();
  if ((file && file.animated === true) || /\.(mp4|webm)$/.test(name)) return "video";
  if (/\.(mp3|wav|ogg|flac|m4a|aac)$/.test(name)) return "audio";
  return "image";
}

// Artifact files come from the canonical {files} task data shape or, after a
// poll, from the persisted raw history body in task data.
function artifactFiles(ctx) {
  const data = (ctx && ctx.data) || {};
  if (data && Array.isArray(data.files)) return data.files;
  const state = (ctx && ctx.state) || {};
  if (state && Array.isArray(state.files)) return state.files;
  return collectFilesFromHistory(data);
}

function artifactFileByKey(files, artifactKey) {
  const counters = { audio: 0, video: 0, image: 0 };
  for (const file of files) {
    const kind = fileKind(file);
    if (kind + "-" + counters[kind]++ === artifactKey) return file;
  }
  return null;
}

function viewURL(baseUrl, file) {
  return (
    baseUrl +
    "/view?filename=" +
    encodeURIComponent(file.filename) +
    "&subfolder=" +
    encodeURIComponent(String(file.subfolder || "")) +
    "&type=" +
    encodeURIComponent(String(file.type || "output"))
  );
}

export function listArtifacts(task) {
  if (task.status !== "SUCCESS") return [];
  const counters = { audio: 0, video: 0, image: 0 };
  const artifacts = [];
  for (const file of artifactFiles(task)) {
    const kind = fileKind(file);
    const artifact = { key: kind + "-" + counters[kind]++, type: kind };
    if (kind === "audio") artifact.mimeType = "audio/mpeg";
    else if (kind === "video") artifact.mimeType = "video/mp4";
    artifacts.push(artifact);
  }
  return artifacts;
}

export function buildContentRequest(ctx) {
  const file = artifactFileByKey(artifactFiles(ctx), ctx.artifactKey);
  if (!file) throw new Error("artifact_not_found");
  return {
    url: viewURL(ctx.baseUrl, file),
    method: ctx.clientRequest.method,
    headers: comfyHeaders(ctx, {}),
  };
}

const legacyRenderers = {
  openai_video: function (task) {
    const statuses = { NOT_START: "queued", SUBMITTED: "queued", QUEUED: "queued", IN_PROGRESS: "in_progress", SUCCESS: "completed", FAILURE: "failed" };
    const output = {
      id: task.task_id,
      object: "video",
      model: task.properties && task.properties.origin_model_name ? task.properties.origin_model_name : "",
      status: statuses[task.status] || "unknown",
      progress: Number(String(task.progress || "0").replace("%", "")),
      created_at: task.created_at,
    };
    const completedAt = Number(task.finished_at || task.updated_at || 0);
    if (completedAt > 0) output.completed_at = completedAt;
    if (task.status === "FAILURE") {
      output.error = { code: "video_generation_failed", message: task.fail_reason || "The video generation task failed." };
    }
    return output;
  },
};

export const protocols = {
  openai_video: {
    decodeRequest: function (ctx) {
      if (!ctx.body || (ctx.body.kind !== "json" && ctx.body.kind !== "multipart")) throw new Error("JSON or multipart body required");
      let req;
      if (ctx.body.kind === "json") {
        req = ctx.body.value;
        if (!req || typeof req !== "object" || Array.isArray(req)) throw new Error("request body must be an object");
        req = Object.assign({}, req);
      } else {
        const first = function (name) {
          const values = (ctx.body.fields || {})[name] || [];
          if (values.length > 1) throw new Error(name + " must be provided once");
          return values[0];
        };
        req = {};
        const fields = ctx.body.fields || {};
        for (const name of Object.keys(fields)) req[name] = first(name);
        for (const file of ctx.body.files || []) {
          if (file.field !== "input_reference") throw new Error("unexpected file field: " + file.field);
          throw new Error("comfyui-minimax-h3 supports text-to-video only");
        }
        // size and resolution are text fields; only numeric fields are coerced
        // (Number("1280x720") would silently become NaN and reset the default).
        for (const key of ["seconds", "seed"]) {
          if (req[key] !== undefined && req[key] !== "") req[key] = Number(req[key]);
        }
      }
      const requested = trimmed(ctx.upstreamModel || ctx.model);
      if (requested && requested !== VIDEO_MODEL) {
        throw new Error("model " + requested + " is not supported on the video endpoint; use " + VIDEO_MODEL);
      }
      const model = chosenModel(ctx, VIDEO_MODEL);
      if (trimmed(req.input_reference) || trimmed(req.image)) throw new Error("comfyui-minimax-h3 supports text-to-video only");
      const prompt = typeof req.prompt === "string" ? req.prompt : "";
      if (!trimmed(prompt)) throw new Error("field prompt is required");
      const seconds = videoSeconds(req);
      const resolution = videoResolutionValue(req);
      // A resolution preset governs the output and ignores the requested size.
      const geometry =
        resolution === "custom" ? parseSize(trimmed(req.size) || DEFAULT_VIDEO_SIZE) : { width: DEFAULT_VIDEO_WIDTH, height: DEFAULT_VIDEO_HEIGHT };
      const requestBody = {
        model: model,
        prompt: prompt,
        seconds: seconds,
        size: geometry.width + "x" + geometry.height,
        resolution: resolution,
      };
      if (req.seed !== undefined && req.seed !== null && req.seed !== "") requestBody.seed = validatedSeed(req.seed);
      return { kind: "submit", model: model, action: "text_to_video", requestBody: requestBody };
    },
    render: function (ctx, task) {
      return legacyRenderers.openai_video(task);
    },
  },
};

function decodeMusicSubmit(ctx) {
  if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
  const body = ctx.body.value;
  if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("request body must be an object");
  const lyrics = trimmed(body.lyrics);
  const style = trimmed(body.style);
  if (!lyrics && !style) throw new Error("lyrics or style is required");
  const requestBody = { model: MUSIC_MODEL, lyrics: lyrics, style: style };
  const abc = trimmed(body.abc);
  if (abc) requestBody.abc = abc;
  requestBody.max_duration = musicMaxDuration(body.max_duration);
  if (body.seed !== undefined && body.seed !== null && body.seed !== "") requestBody.seed = validatedSeed(body.seed);
  return { kind: "submit", model: MUSIC_MODEL, action: "music", requestBody: requestBody };
}

function decodeImageSubmit(ctx) {
  if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
  const body = ctx.body.value;
  if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("request body must be an object");
  const prompt = typeof body.prompt === "string" ? body.prompt : "";
  if (!trimmed(prompt)) throw new Error("field prompt is required");
  const n = body.n === undefined || body.n === null || body.n === "" ? 1 : Number(body.n);
  if (!Number.isInteger(n) || n < 1) throw new Error("n must be a positive integer");
  // The SD1.5 workflow runs batch_size 1; additional copies cannot be billed.
  if (n > 1) throw new Error("comfyui-image supports one image per request");
  const dims = parseSize(trimmed(body.size) || DEFAULT_IMAGE_SIZE);
  const requestBody = { model: IMAGE_MODEL, prompt: prompt, n: 1, size: dims.width + "x" + dims.height };
  const negativePrompt = trimmed(body.negative_prompt);
  if (negativePrompt) requestBody.negative_prompt = negativePrompt;
  if (body.seed !== undefined && body.seed !== null && body.seed !== "") requestBody.seed = validatedSeed(body.seed);
  return { kind: "submit", model: IMAGE_MODEL, action: "text_to_image", requestBody: requestBody };
}

function nativeTask(task) {
  return {
    created_at: task.created_at || 0,
    updated_at: task.updated_at || 0,
    task_id: task.task_id || "",
    platform: task.platform || "comfyui",
    status: task.status || "",
    fail_reason: task.fail_reason || "",
    submit_time: task.created_at || 0,
    finish_time: task.finished_at || 0,
    progress: task.progress || "",
    data: task.data === undefined ? null : task.data,
  };
}

export const native = {
  decodeMusicSubmit: decodeMusicSubmit,
  decodeImageSubmit: decodeImageSubmit,
  renderMusicCreated: function (ctx, task) {
    return { task_id: task.task_id, status: task.status || "IN_PROGRESS" };
  },
  renderMusicTask: function (ctx, task) {
    return nativeTask(task);
  },
  renderImageCreated: function (ctx, task) {
    return { task_id: task.task_id, status: task.status || "IN_PROGRESS" };
  },
  renderImageTask: function (ctx, task) {
    return nativeTask(task);
  },
  error: function (ctx, error) {
    return { code: error.code, message: error.message };
  },
};
