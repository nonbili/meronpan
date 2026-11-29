package bergamot

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	meronpan "github.com/nonbili/meronpan/server"
)

// TestRealBergamotEndToEnd downloads the real Firefox Remote Settings WASM/LID
// artifacts and Mozilla fr->en model into a temp dir, verifies SHA-256 hashes,
// and executes a real translation through the vendored JS glue in Bun/JSC.
// Opt-in: MERONPAN_TEST_REAL_BERGAMOT=1 go test -v ./bergamot -run TestRealBergamotEndToEnd
func TestRealBergamotEndToEnd(t *testing.T) {
	if os.Getenv("MERONPAN_TEST_REAL_BERGAMOT") != "1" {
		t.Skip("set MERONPAN_TEST_REAL_BERGAMOT=1 to run real Bergamot download + WASM translation test")
	}
	bunPath, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("bun not found on PATH")
	}

	glueDir, err := filepath.Abs(filepath.Join("..", "frontend", "public", "bergamot"))
	if err != nil {
		t.Fatalf("resolve glue dir: %v", err)
	}

	store := NewStore(StoreOptions{StateDir: t.TempDir()})
	assetSrv := httptest.NewServer(AssetHandler(store))
	defer assetSrv.Close()

	var eng *Engine
	eng = NewEngine(EngineOptions{
		Store: store,
		Emit: func(name string, data any) {
			if name != "bergamot.job" {
				return
			}
			job := data.(JobRequest)
			go func() {
				reply := runJobInBun(t, bunPath, glueDir, assetSrv.URL, job)
				eng.CompleteJob(reply)
			}()
		},
	})
	eng.SetWebViewStatus(true, "")
	defer func() { _ = eng.Close() }()

	res, err := eng.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           "Bonjour, merci beaucoup pour votre aide aujourd'hui.\n\nA demain matin!",
		TargetLanguage: "en",
	}, nil)
	if err != nil {
		t.Fatalf("real Bergamot Translate(fr->en): %v", err)
	}
	t.Logf("Detected=%q Backend=%q Output=%q", res.SourceLanguage, res.Backend, res.Text)
	if res.SourceLanguage != "fr" || res.Backend != BackendID {
		t.Fatalf("unexpected metadata: %+v", res)
	}
	lower := strings.ToLower(res.Text)
	if !strings.Contains(lower, "thank") || !strings.Contains(lower, "help") || !strings.Contains(res.Text, "\n\n") {
		t.Fatalf("unexpected translation output: %q", res.Text)
	}

	// A two-letter text like "hi" can't be detected confidently: log the real
	// fastText confidence (the worker rejects anything below 0.35), then
	// translate it with an explicit source language, which skips detection.
	detect := runJobInBun(t, bunPath, glueDir, assetSrv.URL, JobRequest{
		JobID: "detect-hi",
		Type:  "detect",
		Text:  "hi",
		Runtime: RuntimeURLs{
			BergamotWasm: AssetPrefix + "runtime/bergamot-translator.wasm",
			FastTextWasm: AssetPrefix + "runtime/fasttext_wasm.wasm",
			LIDModel:     AssetPrefix + "runtime/lid.176.ftz",
		},
	})
	t.Logf(`fastText on "hi": label=%q confidence=%.3f`, detect.SourceLanguage, detect.Confidence)

	res, err = eng.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           "hi",
		TargetLanguage: "de",
		SourceLanguage: "en",
	}, nil)
	if err != nil {
		t.Fatalf(`real Bergamot Translate("hi", en->de): %v`, err)
	}
	t.Logf(`"hi" en->de: Source=%q Output=%q`, res.SourceLanguage, res.Text)
	if res.SourceLanguage != "en" || strings.TrimSpace(res.Text) == "" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func runJobInBun(t *testing.T, bunPath, glueDir, assetBase string, job JobRequest) JobReply {
	t.Helper()
	jobJSON, _ := json.Marshal(job)
	script := `
import fs from "node:fs";
import path from "node:path";

const glueDir = process.env.GLUE_DIR!;
const assetBase = process.env.ASSET_BASE!;
const job = JSON.parse(process.env.JOB_JSON!);

async function fetchBytes(rel: string): Promise<Uint8Array> {
  const resp = await fetch(assetBase + rel);
  if (!resp.ok) throw new Error("fetch " + rel + ": HTTP " + resp.status);
  return new Uint8Array(await resp.arrayBuffer());
}

if (job.type === "detect") {
  const js = fs.readFileSync(path.join(glueDir, "fasttext_wasm.js"), "utf8");
  const loadFT = new Function("__dirname", js + "\nreturn loadFastTextModule;")(glueDir);
  const [wasm, modelBytes] = await Promise.all([
    fetchBytes(job.runtime.fasttextWasm),
    fetchBytes(job.runtime.lidModel),
  ]);
  const ft: any = await loadFT({ wasmBinary: wasm, print: () => {}, printErr: () => {} });
  ft.FS.writeFile("/lid.176.ftz", modelBytes);
  const model = new ft.FastText();
  model.loadModel("/lid.176.ftz");
  const preds = model.predict(job.text.replace(/\s+/g, " "), 1, 0.0);
  const top = preds.get(0);
  const label = String(top[1]).replace(/^__label__/, "");
  console.log(JSON.stringify({ jobId: job.jobId, sourceLanguage: label, confidence: Number(top[0]) }));
} else {
  const js = fs.readFileSync(path.join(glueDir, "bergamot-translator.js"), "utf8");
  const loadBergamot = new Function(js + "\nreturn loadBergamot;")();
  const wasm = await fetchBytes(job.runtime.bergamotWasm);
  const b: any = await new Promise((resolve, reject) => {
    const mod = loadBergamot({
      INITIAL_MEMORY: 41_943_040,
      wasmBinary: wasm,
      print: () => {},
      printErr: () => {},
      onAbort: (e: any) => reject(new Error("abort: " + e)),
      onRuntimeInitialized: async () => { await Promise.resolve(); resolve(mod); },
    });
  });
  const service = new b.BlockingService({ cacheSize: 0 });
  const alloc = (bytes: Uint8Array, align: number) => {
    const m = new b.AlignedMemory(bytes.byteLength, align);
    m.getByteArrayView().set(bytes);
    return m;
  };
  const cfg = "\n            beam-size: 1\n            normalize: 1.0\n            word-penalty: 0\n            max-length-break: 128\n            mini-batch-words: 1024\n            workspace: 128\n            max-length-factor: 2.0\n            skip-cost: true\n            cpu-threads: 0\n            quiet: true\n            quiet-translation: true\n            gemm-precision: int8shiftAlphaAll\n            alignment: soft\n            ";
  const spec = job.models[0];
  const [mBytes, lBytes, vBytes] = await Promise.all([
    fetchBytes(spec.model),
    fetchBytes(spec.lexicalShortlist),
    fetchBytes(spec.vocab),
  ]);
  const vocabs = new b.AlignedMemoryList();
  vocabs.push_back(alloc(vBytes, 64));
  const model = new b.TranslationModel(spec.sourceLanguage, spec.targetLanguage, cfg, alloc(mBytes, 256), alloc(lBytes, 64), vocabs, null);
  const msgs = new b.VectorString();
  const opts = new b.VectorResponseOptions();
  const out = new Array(job.segments.length).fill("");
  const idxs: number[] = [];
  for (let i = 0; i < job.segments.length; i++) {
    if (!job.segments[i].trim()) continue;
    idxs.push(i);
    msgs.push_back(job.segments[i]);
    opts.push_back({ qualityScores: false, alignment: false, html: false });
  }
  const resp = service.translate(model, msgs, opts);
  for (let j = 0; j < idxs.length; j++) {
    out[idxs[j]] = resp.get(j).getTranslatedText();
  }
  console.log(JSON.stringify({ jobId: job.jobId, segments: out }));
}
`
	cmd := exec.Command(bunPath, "-e", script)
	cmd.Env = append(os.Environ(),
		"GLUE_DIR="+glueDir,
		"ASSET_BASE="+assetBase,
		"JOB_JSON="+string(jobJSON),
	)
	rawOut, err := cmd.CombinedOutput()
	if err != nil {
		return JobReply{JobID: job.JobID, Error: string(rawOut) + ": " + err.Error()}
	}
	lines := strings.Split(strings.TrimSpace(string(rawOut)), "\n")
	var reply JobReply
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &reply); err != nil {
		return JobReply{JobID: job.JobID, Error: "unmarshal bun output: " + string(rawOut)}
	}
	return reply
}
