// AppleTranslateBridge.swift — in-process iOS bridge exposing Apple's on-device
// Translation framework via C-callable @_cdecl functions for Go/cgo.
//
// Requires iOS 26+ at runtime (TranslationSession(installedSource:target:)).
// Compiled with deployment target iOS 15.0 and weak-linked against Translation.framework
// so older devices (e.g. iPadOS 17.7) load cleanly and report Apple as unavailable.
// Never blocks the main thread and never logs user text.

import Foundation
import NaturalLanguage
import SwiftUI
import Translation
import UIKit

private struct BridgeRequest: Decodable, Sendable {
    var id: String?
    var type: String?
    var targetId: String?
    var text: String?
    var segments: [String]?
    var source: String?
    var target: String?
}

private struct BridgeResponse: Encodable, Sendable {
    var id: String?
    var ok: Bool?
    var status: String?
    var segments: [String]?
    var source: String?
    var target: String?
    var error: String?
    var code: String?
}

private struct HelperError: LocalizedError {
    var code: String
    var errorDescription: String?
}

private final class ResultBox<T>: @unchecked Sendable {
    private let lock = NSLock()
    private var storage: T

    init(_ initial: T) {
        self.storage = initial
    }

    func set(_ value: T) {
        lock.lock()
        storage = value
        lock.unlock()
    }

    func get() -> T {
        lock.lock()
        defer { lock.unlock() }
        return storage
    }
}

private func encodeResponseCString(_ resp: BridgeResponse) -> UnsafeMutablePointer<CChar> {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.withoutEscapingSlashes, .sortedKeys]
    if let data = try? encoder.encode(resp),
       let str = String(data: data, encoding: .utf8) {
        return strdup(str)!
    }
    return strdup("{\"code\":\"internalError\",\"error\":\"failed to encode response\"}")!
}

private enum DecodedRequest {
    case ok(BridgeRequest)
    case err(BridgeResponse)
}

private func decodeRequest(_ cStr: UnsafePointer<CChar>?) -> DecodedRequest {
    guard let cStr else {
        return .err(BridgeResponse(error: "null request", code: "badRequest"))
    }
    let str = String(cString: cStr)
    guard let data = str.data(using: .utf8) else {
        return .err(BridgeResponse(error: "invalid UTF-8 request", code: "badRequest"))
    }
    do {
        let req = try JSONDecoder().decode(BridgeRequest.self, from: data)
        return .ok(req)
    } catch {
        return .err(BridgeResponse(error: "invalid JSON request: \(error.localizedDescription)", code: "badRequest"))
    }
}

@available(iOS 26.0, *)
private func langID(_ l: Locale.Language) -> String { l.minimalIdentifier }

@available(iOS 26.0, *)
private func errorCode(_ error: Error) -> String {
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

private func errorMessage(_ error: Error) -> String {
    if let le = error as? LocalizedError {
        let parts = [le.errorDescription, le.failureReason].compactMap { $0 }
        if !parts.isEmpty { return parts.joined(separator: " — ") }
    }
    return String(describing: error)
}

@available(iOS 26.0, *)
private func detectLanguage(_ segments: [String]) -> Locale.Language? {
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

private func splitLeadingIndent(_ s: String) -> (indent: String, body: String) {
    guard let firstNonWS = s.firstIndex(where: { !$0.isWhitespace }) else {
        return (s, "")
    }
    return (String(s[..<firstNonWS]), String(s[firstNonWS...]))
}

@available(iOS 26.0, *)
private actor TranslationBridgeActor {
    static let shared = TranslationBridgeActor()

    private struct InFlight {
        var task: Task<BridgeResponse, Never>
        var session: TranslationSession?
        var sessionKey: String?
    }

    private var sessions: [String: TranslationSession] = [:]
    private var inFlight: [String: InFlight] = [:]

    func status(_ req: BridgeRequest) async -> BridgeResponse {
        guard let tgtID = req.target, !tgtID.isEmpty else {
            return BridgeResponse(id: req.id, error: "missing target", code: "badRequest")
        }
        let target = Locale.Language(identifier: tgtID)
        let source: Locale.Language
        if let s = req.source, !s.isEmpty {
            source = Locale.Language(identifier: s)
        } else if let text = req.text, !text.isEmpty, let detected = detectLanguage([text]) {
            source = detected
        } else {
            return BridgeResponse(id: req.id, error: "unable to identify source language", code: "unableToIdentifyLanguage")
        }

        let availability = LanguageAvailability()
        let st = await availability.status(from: source, to: target)
        let statusStr: String
        switch st {
        case .installed:
            statusStr = "installed"
        case .supported:
            statusStr = "supported"
        case .unsupported:
            statusStr = "unsupported"
        @unknown default:
            statusStr = "unsupported"
        }
        return BridgeResponse(
            id: req.id,
            ok: true,
            status: statusStr,
            source: langID(source),
            target: langID(target)
        )
    }

    func translate(_ req: BridgeRequest) async -> BridgeResponse {
        let reqID = req.id ?? UUID().uuidString
        let task = Task<BridgeResponse, Never> {
            await self.runTranslate(req, reqID: reqID)
        }
        inFlight[reqID] = InFlight(task: task, session: nil, sessionKey: nil)
        let resp = await task.value
        inFlight[reqID] = nil
        return resp
    }

    func cancel(requestID: String) {
        if let entry = inFlight.removeValue(forKey: requestID) {
            if let key = entry.sessionKey {
                sessions[key] = nil
            }
            entry.session?.cancel()
            entry.task.cancel()
        }
    }

    func invalidateSession(source: String, target: String) {
        let s = Locale.Language(identifier: source)
        let t = Locale.Language(identifier: target)
        sessions["\(langID(s))>\(langID(t))"] = nil
    }

    private func runTranslate(_ req: BridgeRequest, reqID: String) async -> BridgeResponse {
        do {
            let inputSegments: [String]
            if let segs = req.segments {
                inputSegments = segs
            } else if let text = req.text {
                inputSegments = [text]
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

            var out = inputSegments
            var indents: [Int: String] = [:]
            var batch: [TranslationSession.Request] = []
            for (idx, seg) in inputSegments.enumerated() {
                let (indent, body) = splitLeadingIndent(seg)
                if body.isEmpty {
                    continue
                }
                indents[idx] = indent
                batch.append(TranslationSession.Request(sourceText: body, clientIdentifier: String(idx)))
            }

            if batch.isEmpty {
                return BridgeResponse(id: req.id, segments: out, source: langID(source), target: langID(target))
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
                return BridgeResponse(id: req.id, segments: out, source: resolvedSource, target: resolvedTarget)
            } catch {
                sessions[key] = nil
                throw error
            }
        } catch let e as HelperError {
            return BridgeResponse(id: req.id, error: e.errorDescription, code: e.code)
        } catch {
            return BridgeResponse(id: req.id, error: errorMessage(error), code: errorCode(error))
        }
    }
}

@available(iOS 26.0, *)
private struct TranslationDownloadHostView: View {
    let configuration: TranslationSession.Configuration
    let onComplete: @MainActor (BridgeResponse) -> Void
    let reqID: String?
    let sourceID: String
    let targetID: String

    var body: some View {
        Color.clear
            .frame(width: 1, height: 1)
            .translationTask(configuration) { session in
                do {
                    try await session.prepareTranslation()
                    await MainActor.run {
                        onComplete(BridgeResponse(id: reqID, ok: true, source: sourceID, target: targetID))
                    }
                } catch {
                    let msg = errorMessage(error)
                    let code = errorCode(error)
                    await MainActor.run {
                        onComplete(BridgeResponse(id: reqID, error: msg, code: code))
                    }
                }
            }
    }
}

@available(iOS 26.0, *)
@MainActor
private func topViewController() -> UIViewController? {
    let scenes = UIApplication.shared.connectedScenes
        .compactMap { $0 as? UIWindowScene }
    let activeScene = scenes.first(where: { $0.activationState == .foregroundActive }) ?? scenes.first
    let window = activeScene?.windows.first(where: { $0.isKeyWindow }) ?? activeScene?.windows.first
    var top = window?.rootViewController
    while let presented = top?.presentedViewController {
        top = presented
    }
    return top
}

@available(iOS 26.0, *)
@MainActor
private func presentDownloadPrompt(
    req: BridgeRequest,
    completion: @escaping @Sendable (BridgeResponse) -> Void
) {
    guard let srcID = req.source, !srcID.isEmpty,
          let tgtID = req.target, !tgtID.isEmpty else {
        completion(BridgeResponse(id: req.id, error: "missing source or target language", code: "badRequest"))
        return
    }
    guard let parent = topViewController() else {
        completion(BridgeResponse(id: req.id, error: "no active view controller", code: "internalError"))
        return
    }

    let source = Locale.Language(identifier: srcID)
    let target = Locale.Language(identifier: tgtID)
    let config = TranslationSession.Configuration(source: source, target: target)

    var host: UIHostingController<TranslationDownloadHostView>?
    var completed = false

    let finish: @MainActor (BridgeResponse) -> Void = { resp in
        guard !completed else { return }
        completed = true
        if let hc = host {
            hc.willMove(toParent: nil)
            hc.view.removeFromSuperview()
            hc.removeFromParent()
            host = nil
        }
        if resp.ok == true {
            Task.detached {
                await TranslationBridgeActor.shared.invalidateSession(source: srcID, target: tgtID)
                completion(resp)
            }
        } else {
            completion(resp)
        }
    }

    let view = TranslationDownloadHostView(
        configuration: config,
        onComplete: finish,
        reqID: req.id,
        sourceID: langID(source),
        targetID: langID(target)
    )
    let hc = UIHostingController(rootView: view)
    hc.view.backgroundColor = .clear
    hc.view.isUserInteractionEnabled = false
    hc.view.frame = CGRect(x: 0, y: 0, width: 1, height: 1)
    host = hc

    parent.addChild(hc)
    parent.view.addSubview(hc.view)
    hc.didMove(toParent: parent)
}

// MARK: - C ABI exports

@_cdecl("meronpan_apple_translate_available")
public func meronpan_apple_translate_available() -> Bool {
    if #available(iOS 26.0, *) {
        return true
    }
    return false
}

@_cdecl("meronpan_apple_translate_status_json")
public func meronpan_apple_translate_status_json(_ requestJSON: UnsafePointer<CChar>?) -> UnsafeMutablePointer<CChar> {
    guard #available(iOS 26.0, *) else {
        return encodeResponseCString(BridgeResponse(error: "Apple Translation requires iOS 26 or later", code: "unsupportedOS"))
    }
    if Thread.isMainThread {
        return encodeResponseCString(BridgeResponse(error: "bridge must not be called on main thread", code: "internalError"))
    }
    let req: BridgeRequest
    switch decodeRequest(requestJSON) {
    case .ok(let r): req = r
    case .err(let errResp): return encodeResponseCString(errResp)
    }

    let sem = DispatchSemaphore(value: 0)
    let box = ResultBox<BridgeResponse>(BridgeResponse(id: req.id, error: "no response", code: "internalError"))
    Task.detached {
        let resp = await TranslationBridgeActor.shared.status(req)
        box.set(resp)
        sem.signal()
    }
    sem.wait()
    return encodeResponseCString(box.get())
}

@_cdecl("meronpan_apple_translate_batch_json")
public func meronpan_apple_translate_batch_json(_ requestJSON: UnsafePointer<CChar>?) -> UnsafeMutablePointer<CChar> {
    guard #available(iOS 26.0, *) else {
        return encodeResponseCString(BridgeResponse(error: "Apple Translation requires iOS 26 or later", code: "unsupportedOS"))
    }
    if Thread.isMainThread {
        return encodeResponseCString(BridgeResponse(error: "bridge must not be called on main thread", code: "internalError"))
    }
    let req: BridgeRequest
    switch decodeRequest(requestJSON) {
    case .ok(let r): req = r
    case .err(let errResp): return encodeResponseCString(errResp)
    }

    let sem = DispatchSemaphore(value: 0)
    let box = ResultBox<BridgeResponse>(BridgeResponse(id: req.id, error: "no response", code: "internalError"))
    Task.detached {
        let resp = await TranslationBridgeActor.shared.translate(req)
        box.set(resp)
        sem.signal()
    }
    sem.wait()
    return encodeResponseCString(box.get())
}

@_cdecl("meronpan_apple_translate_cancel")
public func meronpan_apple_translate_cancel(_ requestID: UnsafePointer<CChar>?) {
    guard #available(iOS 26.0, *), let requestID else { return }
    let id = String(cString: requestID)
    guard !id.isEmpty else { return }
    Task.detached {
        await TranslationBridgeActor.shared.cancel(requestID: id)
    }
}

@_cdecl("meronpan_apple_translate_download_json")
public func meronpan_apple_translate_download_json(_ requestJSON: UnsafePointer<CChar>?) -> UnsafeMutablePointer<CChar> {
    guard #available(iOS 26.0, *) else {
        return encodeResponseCString(BridgeResponse(error: "Apple Translation requires iOS 26 or later", code: "unsupportedOS"))
    }
    if Thread.isMainThread {
        return encodeResponseCString(BridgeResponse(error: "bridge must not be called on main thread", code: "internalError"))
    }
    let req: BridgeRequest
    switch decodeRequest(requestJSON) {
    case .ok(let r): req = r
    case .err(let errResp): return encodeResponseCString(errResp)
    }

    let sem = DispatchSemaphore(value: 0)
    let box = ResultBox<BridgeResponse>(BridgeResponse(id: req.id, error: "no response", code: "internalError"))
    Task { @MainActor in
        presentDownloadPrompt(req: req) { resp in
            box.set(resp)
            sem.signal()
        }
    }
    sem.wait()
    return encodeResponseCString(box.get())
}
