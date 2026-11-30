import { observable } from "@legendapp/state";
import {
  checkForUpdate,
  downloadUpdate,
  fetchUpdateStatus,
  installUpdate,
  type UpdateStatus,
} from "../lib/update";
import { setDismissedUpdateVersion } from "./app";

export const EMPTY_UPDATE_STATUS: UpdateStatus = {
  state: "idle",
  channel: "unknown",
  managed: false,
  supported: false,
  currentVersion: "",
  latestVersion: "",
  pubDate: "",
  downloaded: 0,
  total: 0,
  error: "",
  releasesUrl: "",
};

export const update$ = observable<{
  status: UpdateStatus;
  installErrorDismissed: boolean;
}>({
  status: EMPTY_UPDATE_STATUS,
  installErrorDismissed: false,
});

export function applyUpdateStatus(status: UpdateStatus | null | undefined) {
  if (!status || typeof status.state !== "string") return;
  const prevError = update$.status.installError.peek();
  update$.status.set({ ...EMPTY_UPDATE_STATUS, ...status });
  if (status.installError && status.installError !== prevError) {
    update$.installErrorDismissed.set(false);
  }
}

/** Load the current status without hitting the network. */
export async function loadUpdateStatus(): Promise<void> {
  try {
    const status = await fetchUpdateStatus();
    applyUpdateStatus(status);
  } catch {
    // No backend or unsupported command: stay idle.
  }
}

/** Ask the backend to fetch the manifest and compare versions. */
export async function runUpdateCheck(): Promise<void> {
  try {
    applyUpdateStatus(await checkForUpdate());
  } catch {
    // Network failures are reflected in the emitted status.
  }
}

export async function startUpdateDownload(): Promise<void> {
  try {
    applyUpdateStatus(await downloadUpdate());
  } catch {
    // Error state arrives via the event.
  }
}

export async function applyDownloadedUpdate(): Promise<void> {
  try {
    applyUpdateStatus(await installUpdate());
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    if (msg) {
      update$.status.error.set(msg);
    }
  }
}

/**
 * Whether the "an update is ready" banner should show: an update the user has
 * neither started nor dismissed.
 */
export function shouldShowUpdateBanner(
  status: UpdateStatus,
  dismissedVersion: string | null,
): boolean {
  if (!status.supported) return false;
  if (status.state !== "available" && status.state !== "ready") return false;
  if (!status.latestVersion) return false;
  return dismissedVersion !== status.latestVersion;
}

export function dismissUpdateBanner(): void {
  const version = update$.status.latestVersion.peek();
  if (version) {
    void setDismissedUpdateVersion(version);
  }
}

export function dismissInstallErrorBanner(): void {
  update$.installErrorDismissed.set(true);
}

export function resetUpdateState(): void {
  update$.status.set(EMPTY_UPDATE_STATUS);
  update$.installErrorDismissed.set(false);
}
