// In-app changelog: the GitHub releases atom feed, fetched and parsed by the
// Go side (changelog.go).
import { invoke } from "./bridge";

export interface ChangelogRelease {
  version: string;
  tag: string;
  date: string;
  notes: string[];
}

export async function fetchChangelog(): Promise<ChangelogRelease[]> {
  const res = await invoke<{ releases?: ChangelogRelease[] }>(
    "changelog.fetch",
  );
  return res?.releases ?? [];
}
