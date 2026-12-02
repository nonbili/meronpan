/// <reference lib="webworker" />

/*
 * Bergamot on-device translation + fastText language identification Web Worker.
 * Loads Mozilla's bergamot-translator.wasm (MPL-2.0) and fastText LID model
 * served by Meronpan's local asset handler, caches models in a bounded LRU,
 * and unloads models after idle timeout to reclaim WASM heap memory.
 */

interface RuntimeURLs {
  bergamotWasm: string;
  fasttextWasm: string;
  lidModel: string;
}

interface ModelURLSet {
  pairKey: string;
  sourceLanguage: string;
  targetLanguage: string;
  architecture: string;
  model: string;
  lexicalShortlist: string;
  vocab?: string;
  srcVocab?: string;
  trgVocab?: string;
}

interface JobRequest {
  jobId: string;
  type: "detect" | "translate";
  text?: string;
  segments?: string[];
  runtime: RuntimeURLs;
  models?: ModelURLSet[];
}

interface JobReply {
  jobId: string;
  sourceLanguage?: string;
  confidence?: number;
  segments?: string[];
  problem?: string;
  error?: string;
}

interface ConfigureRequest {
  type: "configure";
  maxCachedModels?: number;
  modelIdleMs?: number;
}

interface EvictRequest {
  type: "evict";
}

type WorkerMessage = JobRequest | ConfigureRequest | EvictRequest;

const ALIGNMENTS = {
  model: 256,
  lex: 64,
  vocab: 64,
} as const;

let maxCachedModels = 2;
let modelIdleMs = 5 * 60 * 1000;
const LID_MIN_CONFIDENCE = 0.35;

let bergamotPromise: Promise<any> | null = null;
let bergamotService: any = null;
let fasttextPromise: Promise<any> | null = null;

interface CachedModel {
  key: string;
  model: any;
  lastUsed: number;
}

const modelCache = new Map<string, CachedModel>();
let idleTimer: ReturnType<typeof setTimeout> | null = null;

declare function importScripts(...urls: string[]): void;

async function fetchBytes(url: string): Promise<Uint8Array> {
  const resp = await fetch(url);
  if (!resp.ok) {
    throw new Error(`fetch ${url}: HTTP ${resp.status}`);
  }
  return new Uint8Array(await resp.arrayBuffer());
}

async function ensureBergamot(wasmURL: string): Promise<any> {
  if (!bergamotPromise) {
    bergamotPromise = (async () => {
      importScripts("/bergamot/bergamot-translator.js");
      const loadBergamot = (self as any).loadBergamot;
      if (typeof loadBergamot !== "function") {
        throw new Error("loadBergamot glue not found");
      }
      const wasmBinary = await fetchBytes(wasmURL);
      const instance = await new Promise<any>((resolve, reject) => {
        const mod = loadBergamot({
          INITIAL_MEMORY: 41_943_040,
          wasmBinary,
          print: () => {},
          printErr: () => {},
          onAbort(msg: unknown) {
            reject(new Error(`Bergamot WASM aborted: ${String(msg)}`));
          },
          onRuntimeInitialized: async () => {
            await Promise.resolve();
            resolve(mod);
          },
        });
      });
      bergamotService = new instance.BlockingService({ cacheSize: 0 });
      return instance;
    })().catch((err) => {
      bergamotPromise = null;
      throw err;
    });
  }
  return bergamotPromise;
}

async function ensureFastText(wasmURL: string, modelURL: string): Promise<any> {
  if (!fasttextPromise) {
    fasttextPromise = (async () => {
      importScripts("/bergamot/fasttext_wasm.js");
      const loadFastTextModule = (self as any).loadFastTextModule;
      if (typeof loadFastTextModule !== "function") {
        throw new Error("loadFastTextModule glue not found");
      }
      const [wasmBinary, modelBytes] = await Promise.all([
        fetchBytes(wasmURL),
        fetchBytes(modelURL),
      ]);
      const ft = await loadFastTextModule({
        wasmBinary,
        print: () => {},
        printErr: () => {},
      });
      ft.FS.writeFile("/lid.176.ftz", modelBytes);
      const model = new ft.FastText();
      model.loadModel("/lid.176.ftz");
      return model;
    })().catch((err) => {
      fasttextPromise = null;
      throw err;
    });
  }
  return fasttextPromise;
}

function generateTextConfig(config: Record<string, string>): string {
  const indent = "            ";
  let out = "\n";
  for (const [k, v] of Object.entries(config)) {
    out += `${indent}${k}: ${v}\n`;
  }
  return out + indent;
}

function allocateAligned(
  bergamot: any,
  bytes: Uint8Array,
  alignment: number,
): any {
  const mem = new bergamot.AlignedMemory(bytes.byteLength, alignment);
  mem.getByteArrayView().set(bytes);
  return mem;
}

function evictAllModels() {
  if (idleTimer !== null) {
    clearTimeout(idleTimer);
    idleTimer = null;
  }
  for (const entry of modelCache.values()) {
    try {
      entry.model.delete();
    } catch {
      // Ignore cleanup error.
    }
  }
  modelCache.clear();
}

function scheduleIdleUnload() {
  if (idleTimer !== null) {
    clearTimeout(idleTimer);
  }
  idleTimer = setTimeout(() => {
    idleTimer = null;
    const now = Date.now();
    for (const [key, entry] of modelCache.entries()) {
      if (now - entry.lastUsed >= modelIdleMs) {
        try {
          entry.model.delete();
        } catch {
          // Ignore cleanup error.
        }
        modelCache.delete(key);
      }
    }
    if (modelCache.size > 0) {
      scheduleIdleUnload();
    } else {
      self.postMessage({ type: "idle-empty" });
    }
  }, modelIdleMs);
}

function evictLRUIfNeeded(
  protectedKeys: Set<string>,
  targetLimit = maxCachedModels - 1,
) {
  const limit = Math.max(0, targetLimit);
  while (modelCache.size > limit) {
    let oldestKey: string | null = null;
    let oldestTime = Infinity;
    for (const [key, entry] of modelCache.entries()) {
      if (protectedKeys.has(key)) continue;
      if (entry.lastUsed < oldestTime) {
        oldestTime = entry.lastUsed;
        oldestKey = key;
      }
    }
    if (!oldestKey) break;
    const entry = modelCache.get(oldestKey);
    modelCache.delete(oldestKey);
    try {
      entry?.model.delete();
    } catch {
      // Ignore cleanup error.
    }
  }
}

async function getOrLoadModel(
  bergamot: any,
  spec: ModelURLSet,
  protectedKeys: Set<string>,
): Promise<any> {
  const cacheKey = `${spec.pairKey}:${spec.model}`;
  const cached = modelCache.get(cacheKey);
  if (cached) {
    cached.lastUsed = Date.now();
    scheduleIdleUnload();
    return cached.model;
  }

  evictLRUIfNeeded(protectedKeys);

  const fetches: Promise<Uint8Array>[] = [
    fetchBytes(spec.model),
    fetchBytes(spec.lexicalShortlist),
  ];
  const hasSharedVocab = Boolean(spec.vocab);
  if (hasSharedVocab) {
    fetches.push(fetchBytes(spec.vocab!));
  } else {
    fetches.push(fetchBytes(spec.srcVocab!), fetchBytes(spec.trgVocab!));
  }

  const buffers = await Promise.all(fetches);
  const modelMem = allocateAligned(bergamot, buffers[0], ALIGNMENTS.model);
  const lexMem = allocateAligned(bergamot, buffers[1], ALIGNMENTS.lex);
  const vocabList = new bergamot.AlignedMemoryList();

  if (hasSharedVocab) {
    vocabList.push_back(
      allocateAligned(bergamot, buffers[2], ALIGNMENTS.vocab),
    );
  } else {
    vocabList.push_back(
      allocateAligned(bergamot, buffers[2], ALIGNMENTS.vocab),
    );
    vocabList.push_back(
      allocateAligned(bergamot, buffers[3], ALIGNMENTS.vocab),
    );
  }

  const config = generateTextConfig({
    "beam-size": "1",
    normalize: "1.0",
    "word-penalty": "0",
    "max-length-break": "128",
    "mini-batch-words": "1024",
    workspace: "128",
    "max-length-factor": "2.0",
    "skip-cost": "true",
    "cpu-threads": "0",
    quiet: "true",
    "quiet-translation": "true",
    "gemm-precision": "int8shiftAlphaAll",
    alignment: "soft",
  });

  const model = new bergamot.TranslationModel(
    spec.sourceLanguage,
    spec.targetLanguage,
    config,
    modelMem,
    lexMem,
    vocabList,
    null,
  );

  modelCache.set(cacheKey, { key: cacheKey, model, lastUsed: Date.now() });
  scheduleIdleUnload();
  return model;
}

async function handleDetect(req: JobRequest): Promise<JobReply> {
  const raw = (req.text ?? "").trim();
  if (!raw || !/\p{L}/u.test(raw)) {
    return { jobId: req.jobId, problem: "unknown_language" };
  }
  const ft = await ensureFastText(
    req.runtime.fasttextWasm,
    req.runtime.lidModel,
  );
  const sample = raw.replace(/\s+/g, " ").slice(0, 4096);
  const preds = ft.predict(sample, 1, 0.0);
  if (!preds || preds.size() === 0) {
    return { jobId: req.jobId, problem: "unknown_language" };
  }
  const top = preds.get(0);
  const confidence = Number(top[0] ?? 0);
  const label = String(top[1] ?? "")
    .replace(/^__label__/, "")
    .trim();
  if (!label || confidence < LID_MIN_CONFIDENCE) {
    return { jobId: req.jobId, problem: "unknown_language", confidence };
  }
  return {
    jobId: req.jobId,
    sourceLanguage: label,
    confidence,
  };
}

async function handleTranslate(req: JobRequest): Promise<JobReply> {
  const segments = req.segments ?? [];
  const modelsSpec = req.models ?? [];
  if (modelsSpec.length === 0 || modelsSpec.length > 2) {
    return {
      jobId: req.jobId,
      error: `invalid model count: ${modelsSpec.length}`,
    };
  }

  const bergamot = await ensureBergamot(req.runtime.bergamotWasm);
  const protectedKeys = new Set(
    modelsSpec.map((m) => `${m.pairKey}:${m.model}`),
  );
  const loadedModels: any[] = [];
  for (const spec of modelsSpec) {
    loadedModels.push(await getOrLoadModel(bergamot, spec, protectedKeys));
  }

  // Collect only non-empty segments for translation while preserving blank lines
  // and leading indentation verbatim.
  const out = new Array<string>(segments.length);
  const nonEmptyIdx: number[] = [];
  const leadingWS: string[] = [];

  const messages = new bergamot.VectorString();
  const options = new bergamot.VectorResponseOptions();
  let responses: any = null;

  try {
    for (let i = 0; i < segments.length; i++) {
      const seg = segments[i];
      if (!seg.trim()) {
        out[i] = seg;
        continue;
      }
      const wsMatch = seg.match(/^(\s*)/);
      const indent = wsMatch ? wsMatch[1] : "";
      const body = seg.slice(indent.length);
      nonEmptyIdx.push(i);
      leadingWS.push(indent);
      messages.push_back(body);
      options.push_back({
        qualityScores: false,
        alignment: false,
        html: false,
      });
    }

    if (nonEmptyIdx.length > 0) {
      if (loadedModels.length === 1) {
        responses = bergamotService.translate(
          loadedModels[0],
          messages,
          options,
        );
      } else {
        responses = bergamotService.translateViaPivoting(
          loadedModels[0],
          loadedModels[1],
          messages,
          options,
        );
      }
      for (let j = 0; j < nonEmptyIdx.length; j++) {
        const translated = responses.get(j).getTranslatedText();
        out[nonEmptyIdx[j]] = leadingWS[j] + translated;
      }
    }

    return { jobId: req.jobId, segments: out };
  } finally {
    try {
      responses?.delete();
    } catch {
      // Ignore cleanup error.
    }
    try {
      messages.delete();
    } catch {
      // Ignore cleanup error.
    }
    try {
      options.delete();
    } catch {
      // Ignore cleanup error.
    }
    if (modelCache.size > maxCachedModels) {
      evictLRUIfNeeded(new Set(), maxCachedModels);
    }
  }
}

self.onmessage = async (event: MessageEvent<WorkerMessage>) => {
  const msg = event.data;
  if (!msg) return;
  if (msg.type === "configure") {
    if (typeof msg.maxCachedModels === "number" && msg.maxCachedModels >= 1) {
      maxCachedModels = Math.floor(msg.maxCachedModels);
    }
    if (typeof msg.modelIdleMs === "number" && msg.modelIdleMs > 0) {
      modelIdleMs = Math.floor(msg.modelIdleMs);
    }
    if (modelCache.size > maxCachedModels) {
      evictLRUIfNeeded(new Set(), maxCachedModels);
    }
    if (modelCache.size > 0) {
      scheduleIdleUnload();
    }
    return;
  }
  if (msg.type === "evict") {
    evictAllModels();
    return;
  }
  const req = msg;
  if (!req.jobId) return;
  try {
    const reply =
      req.type === "detect"
        ? await handleDetect(req)
        : await handleTranslate(req);
    self.postMessage(reply);
  } catch (err) {
    self.postMessage({
      jobId: req.jobId,
      error: err instanceof Error ? err.message : String(err),
    } satisfies JobReply);
  }
};
