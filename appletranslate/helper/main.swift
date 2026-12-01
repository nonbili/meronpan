// meronpan-apple-translate — macOS sidecar helper exposing Apple's on-device
// Translation framework over newline-delimited JSON (NDJSON) on stdin/stdout.
//
// Requests (one JSON object per line on stdin):
//   {"id":"1","type":"ping"}
//   {"id":"2","type":"translate","segments":["..."],"source":"en","target":"ja"}
//   {"id":"3","type":"cancel","targetId":"2"}                     cancel in-flight translate
//
// Responses (one JSON object per line on stdout):
//   {"id":"1","ok":true}
//   {"id":"2","segments":["..."],"source":"en","target":"ja"}
//   {"id":"2","error":"...","code":"notInstalled"}
//
// Cancel requests emit no separate response; the cancelled translate request
// itself emits a single response (either code "cancelled" or a late success),
// keeping the NDJSON stream strictly one response per translate request.
//
// Requires macOS 26+ at runtime (TranslationSession(installedSource:target:)).
// Compiled with deployment target macOS 15.0 so older systems fail cleanly with
// {"code":"unsupportedOS",...} instead of a dyld crash. Never logs user text.

import Foundation
import NaturalLanguage
import Translation

struct Request: Decodable {
    var id: String?
    var type: String?
    var targetId: String?
    var text: String?
    var segments: [String]?
    var source: String?
    var target: String?
}

struct Response: Encodable {
    var id: String?
    var ok: Bool?
    var text: String?
    var segments: [String]?
    var source: String?
    var target: String?
    var error: String?
    var code: String?
}

final class OutputWriter: @unchecked Sendable {
    private let lock = NSLock()
    private let encoder: JSONEncoder = {
        let e = JSONEncoder()
        e.outputFormatting = [.withoutEscapingSlashes, .sortedKeys]
        return e
    }()

    func emit(_ r: Response) {
        lock.lock()
        defer { lock.unlock() }
        guard var data = try? encoder.encode(r) else { return }
        data.append(0x0A)
        FileHandle.standardOutput.write(data)
    }
}

let output = OutputWriter()

func langID(_ l: Locale.Language) -> String { l.minimalIdentifier }

@available(macOS 26.0, *)
func errorCode(_ error: Error) -> String {
    if error is CancellationError {
        return "cancelled"
    }
    switch error {
    case TranslationError.notInstalled: return "notInstalled"
    case TranslationError.unsupportedSourceLanguage: return "unsupportedSourceLanguage"
    case TranslationError.unsupportedTargetLanguage: return "unsupportedTargetLanguage"
    case TranslationError.unsupportedLanguagePairing: return "unsupportedLanguagePairing"
    case TranslationError.unableToIdentifyLanguage: return "unableToIdentifyLanguage"
    case TranslationError.nothingToTranslate: return "nothingToTranslate"
    case TranslationError.alreadyCancelled: return "cancelled"
    case TranslationError.internalError: return "internalError"
    case is DecodingError: return "badRequest"
    default: return "unknown"
    }
}

func errorMessage(_ error: Error) -> String {
    if let le = error as? LocalizedError {
        let parts = [le.errorDescription, le.failureReason].compactMap { $0 }
        if !parts.isEmpty { return parts.joined(separator: " — ") }
    }
    return String(describing: error)
}

struct HelperError: LocalizedError {
    var code: String
    var errorDescription: String?
}

func detectLanguage(_ segments: [String]) -> Locale.Language? {
    let joined = segments
        .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
        .filter { !$0.isEmpty }
        .joined(separator: "\n")
    guard !joined.isEmpty else { return nil }
    let recognizer = NLLanguageRecognizer()
    recognizer.processString(joined)
    guard let lang = recognizer.dominantLanguage, lang != .undetermined else { return nil }
    return Locale.Language(identifier: lang.rawValue)
}

/// Splits leading horizontal/vertical whitespace from a segment so indentation
/// is preserved verbatim around translated text.
func splitLeadingIndent(_ s: String) -> (indent: String, body: String) {
    guard let firstNonWS = s.firstIndex(where: { !$0.isWhitespace }) else {
        return (s, "")
    }
    return (String(s[..<firstNonWS]), String(s[firstNonWS...]))
}

@available(macOS 26.0, *)
@MainActor
final class Helper {
    private struct InFlight {
        var task: Task<Void, Never>
        var session: TranslationSession?
        var sessionKey: String?
    }

    private var sessions: [String: TranslationSession] = [:]
    private var inFlight: [String: InFlight] = [:]

    func handle(line: Substring) {
        let trimmed = line.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return }
        let req: Request
        do {
            req = try JSONDecoder().decode(Request.self, from: Data(trimmed.utf8))
        } catch {
            output.emit(Response(error: "invalid JSON request: \(error.localizedDescription)", code: "badRequest"))
            return
        }
        switch req.type ?? "translate" {
        case "ping":
            output.emit(Response(id: req.id, ok: true))
        case "cancel":
            handleCancel(req)
        case "translate":
            startTranslate(req)
        default:
            output.emit(Response(id: req.id, error: "unknown request type \(req.type ?? "")", code: "badRequest"))
        }
    }

    func waitAll() async {
        while !inFlight.isEmpty {
            let tasks = inFlight.values.map(\.task)
            for t in tasks {
                await t.value
            }
        }
    }

    private func handleCancel(_ req: Request) {
        let targetID = (req.targetId?.isEmpty == false ? req.targetId : req.id) ?? ""
        if let entry = inFlight.removeValue(forKey: targetID) {
            if let key = entry.sessionKey {
                sessions[key] = nil
            }
            entry.session?.cancel()
            entry.task.cancel()
        }
    }

    private func startTranslate(_ req: Request) {
        let reqID = req.id ?? UUID().uuidString
        let task = Task { @MainActor in
            await self.runTranslate(req, reqID: reqID)
            self.inFlight[reqID] = nil
        }
        inFlight[reqID] = InFlight(task: task, session: nil, sessionKey: nil)
    }

    private func runTranslate(_ req: Request, reqID: String) async {
        do {
            let inputSegments: [String]
            let singleTextMode: Bool
            if let segs = req.segments {
                inputSegments = segs
                singleTextMode = false
            } else if let text = req.text {
                inputSegments = [text]
                singleTextMode = true
            } else {
                throw HelperError(code: "nothingToTranslate", errorDescription: "empty text")
            }

            guard let tgtID = req.target, !tgtID.isEmpty else {
                throw HelperError(code: "badRequest", errorDescription: "missing target")
            }
            let target = Locale.Language(identifier: tgtID)
            let source: Locale.Language
            if let s = req.source, !s.isEmpty {
                source = Locale.Language(identifier: s)
            } else if let d = detectLanguage(inputSegments) {
                source = d
            } else {
                throw TranslationError.unableToIdentifyLanguage
            }

            // Prepare batch for non-whitespace segments, keeping leading indent.
            var out = inputSegments
            var indents: [Int: String] = [:]
            var batch: [TranslationSession.Request] = []
            for (idx, seg) in inputSegments.enumerated() {
                let (indent, body) = splitLeadingIndent(seg)
                if body.isEmpty {
                    // Empty or whitespace-only segment: pass through untouched.
                    continue
                }
                indents[idx] = indent
                batch.append(TranslationSession.Request(sourceText: body, clientIdentifier: String(idx)))
            }

            if batch.isEmpty {
                if singleTextMode {
                    output.emit(Response(id: req.id, text: out.first ?? "", source: langID(source), target: langID(target)))
                } else {
                    output.emit(Response(id: req.id, segments: out, source: langID(source), target: langID(target)))
                }
                return
            }

            let key = "\(langID(source))>\(langID(target))"
            let session: TranslationSession
            if let cached = sessions[key] {
                session = cached
            } else {
                session = TranslationSession(installedSource: source, target: target)
                sessions[key] = session
            }
            if var entry = inFlight[reqID] {
                entry.session = session
                entry.sessionKey = key
                inFlight[reqID] = entry
            }

            var resolvedSource = langID(source)
            var resolvedTarget = langID(target)
            var received = Set<Int>()
            do {
                for try await res in session.translate(batch: batch) {
                    try Task.checkCancellation()
                    if let idStr = res.clientIdentifier, let idx = Int(idStr), let indent = indents[idx] {
                        out[idx] = indent + res.targetText
                        received.insert(idx)
                    }
                    resolvedSource = langID(res.sourceLanguage)
                    resolvedTarget = langID(res.targetLanguage)
                }
                try Task.checkCancellation()
                if received.count != indents.count {
                    throw HelperError(
                        code: "badOutput",
                        errorDescription: "partial translation: received \(received.count) of \(indents.count) segments"
                    )
                }
                if singleTextMode {
                    output.emit(Response(id: req.id, text: out.first ?? "", source: resolvedSource, target: resolvedTarget))
                } else {
                    output.emit(Response(id: req.id, segments: out, source: resolvedSource, target: resolvedTarget))
                }
            } catch {
                // Evict failed or cancelled sessions so subsequent requests
                // start fresh (e.g. after a language pack is installed or after
                // session.cancel() marks the session permanently cancelled).
                sessions[key] = nil
                throw error
            }
        } catch let e as HelperError {
            output.emit(Response(id: req.id, error: e.errorDescription, code: e.code))
        } catch {
            output.emit(Response(id: req.id, error: errorMessage(error), code: errorCode(error)))
        }
    }
}

@main
struct Main {
    @MainActor
    static func main() async {
        guard #available(macOS 26.0, *) else {
            output.emit(Response(error: "Apple Translation requires macOS 26 or later", code: "unsupportedOS"))
            exit(2)
        }
        let helper = Helper()
        do {
            for try await line in FileHandle.standardInput.bytes.lines {
                helper.handle(line: Substring(line))
            }
            await helper.waitAll()
        } catch {
            output.emit(Response(error: "stdin: \(error)", code: "io"))
            exit(1)
        }
    }
}
