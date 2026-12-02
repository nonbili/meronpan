import { invoke } from "./bridge";

// Minimal valid WebAssembly module containing a 128-bit SIMD instruction (v128.const).
const WASM_SIMD_PROBE = new Uint8Array([
  0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00, 0x01, 0x05, 0x01, 0x60, 0x00,
  0x01, 0x7b, 0x03, 0x02, 0x01, 0x00, 0x0a, 0x16, 0x01, 0x14, 0x00, 0xfd, 0x0c,
  0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
  0x00, 0x00, 0x00, 0x0b,
]);

export function detectBergamotSupport(): {
  available: boolean;
  reason: string;
} {
  if (typeof WebAssembly === "undefined" || typeof Worker === "undefined") {
    return {
      available: false,
      reason: "WebAssembly or Web Workers are unavailable in this WebView",
    };
  }
  try {
    if (!WebAssembly.validate(WASM_SIMD_PROBE)) {
      return {
        available: false,
        reason: "WebAssembly SIMD is not supported in this WebView",
      };
    }
  } catch {
    return {
      available: false,
      reason: "WebAssembly SIMD validation failed in this WebView",
    };
  }
  return { available: true, reason: "" };
}

const MOBILE_MAX_CACHED_MODELS = 1;
const MOBILE_MODEL_IDLE_MS = 60 * 1000;

let workerConfig: { maxCachedModels: number; modelIdleMs: number } | null =
  null;
let activeWorkerRef: Worker | null = null;

function isLikelyMobileHost(): boolean {
  if (typeof window !== "undefined") {
    const platform = (window as any).wails?.platform?.();
    if (platform === "android" || platform === "ios") {
      return true;
    }
  }
  if (typeof navigator !== "undefined") {
    return /Android|iPhone|iPad|iPod/i.test(navigator.userAgent);
  }
  return false;
}

export function configureBergamotForMobile(): void {
  // Mobile runs Bergamot + fastText natively in Go/C++; shut down any WASM
  // worker if one was somehow started.
  workerConfig = {
    maxCachedModels: MOBILE_MAX_CACHED_MODELS,
    modelIdleMs: MOBILE_MODEL_IDLE_MS,
  };
  if (activeWorkerRef) {
    activeWorkerRef.terminate();
    activeWorkerRef = null;
  }
}

/**
 * Connects Meronpan's Go backend to the Bergamot Web Worker so both GUI and
 * localhost MCP requests can run on-device translation (even while hidden in tray).
 * On Android and iOS, Bergamot runs natively in-process so no Web Worker is started.
 */
export function startBergamotBridge(onReady?: () => void): () => void {
  if (isLikelyMobileHost()) {
    queueMicrotask(() => {
      onReady?.();
    });
    return () => {};
  }
  const support = detectBergamotSupport();
  void invoke("bergamot.ready", support)
    .then(() => {
      onReady?.();
    })
    .catch(() => undefined);

  if (!support.available) {
    return () => {};
  }

  let worker: Worker | null = null;
  let activeJobId: string | null = null;
  let terminateWhenIdle = false;
  const cancelledJobs = new Set<string>();

  const terminateWorker = () => {
    if (worker) {
      worker.terminate();
      worker = null;
      activeWorkerRef = null;
    }
    terminateWhenIdle = false;
  };

  const ensureWorker = (): Worker => {
    if (worker) return worker;
    const w = new Worker(
      new URL("../workers/bergamot.worker.ts", import.meta.url),
    );
    if (workerConfig) {
      w.postMessage({ type: "configure", ...workerConfig });
    }
    w.onmessage = (event: MessageEvent<any>) => {
      const reply = event.data;
      if (reply?.type === "idle-empty") {
        // On mobile, terminating the idle worker returns WASM linear memory
        // (which cannot shrink in place) back to the OS.
        if (workerConfig && activeJobId === null) {
          terminateWorker();
        }
        return;
      }
      if (!reply?.jobId) return;
      if (activeJobId === reply.jobId) {
        activeJobId = null;
      }
      if (cancelledJobs.has(reply.jobId)) {
        cancelledJobs.delete(reply.jobId);
        if (terminateWhenIdle && activeJobId === null) {
          terminateWorker();
        }
        return;
      }
      void invoke("bergamot.reply", reply).catch(() => undefined);
      if (terminateWhenIdle && activeJobId === null) {
        terminateWorker();
      }
    };
    w.onerror = (event) => {
      const failedId = activeJobId;
      activeJobId = null;
      worker = null;
      activeWorkerRef = null;
      terminateWhenIdle = false;
      w.terminate();
      if (failedId && !cancelledJobs.has(failedId)) {
        void invoke("bergamot.reply", {
          jobId: failedId,
          error: event.message || "Bergamot worker crashed",
        }).catch(() => undefined);
      }
    };
    worker = w;
    activeWorkerRef = w;
    return w;
  };

  const eventsOn = (window as any).runtime?.EventsOn;
  const offJob =
    typeof eventsOn === "function"
      ? eventsOn("bergamot.job", (job: any) => {
          if (!job?.jobId) return;
          activeJobId = job.jobId;
          ensureWorker().postMessage(job);
        })
      : null;

  const offCancel =
    typeof eventsOn === "function"
      ? eventsOn("bergamot.cancel", (payload: any) => {
          const jobId = payload?.jobId;
          if (!jobId) return;
          cancelledJobs.add(jobId);
          if (activeJobId === jobId && worker) {
            activeJobId = null;
            terminateWorker();
          }
        })
      : null;

  const offLowMemory =
    typeof eventsOn === "function"
      ? eventsOn("bergamot.lowMemory", () => {
          if (!worker) return;
          if (activeJobId === null) {
            // Terminate the idle worker so WebAssembly linear memory is
            // immediately returned to the OS.
            terminateWorker();
          } else {
            terminateWhenIdle = true;
            worker.postMessage({ type: "evict" });
          }
        })
      : null;

  return () => {
    if (typeof offJob === "function") offJob();
    if (typeof offCancel === "function") offCancel();
    if (typeof offLowMemory === "function") offLowMemory();
    terminateWorker();
  };
}
