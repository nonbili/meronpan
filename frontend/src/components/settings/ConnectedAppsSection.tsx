import { useEffect, useState } from "react";
import { useValue } from "@legendapp/state/react";
import { AlertCircle, CheckCircle2 } from "lucide-react";
import { useTranslation } from "../../lib/i18n";
import { appInfo$ } from "../../states/app";
import { mcpStatus$, revokeMCPClient, saveMCPPort } from "../../states/mcp";

function formatDate(iso: string, locale: string): string {
  const parsed = Date.parse(iso);
  if (Number.isNaN(parsed)) return iso;
  try {
    return new Intl.DateTimeFormat(locale, {
      month: "short",
      day: "numeric",
      year: "numeric",
    }).format(new Date(parsed));
  } catch {
    return iso;
  }
}

export function ConnectedAppsSection() {
  const { t, locale } = useTranslation();
  const mcpStatus = useValue(mcpStatus$);
  const appInfo = useValue(appInfo$);

  const [portInput, setPortInput] = useState(String(mcpStatus?.port ?? 43828));
  const [savingPort, setSavingPort] = useState(false);
  const [portError, setPortError] = useState<string | null>(null);
  const [revokingId, setRevokingId] = useState<string | null>(null);

  useEffect(() => {
    setPortInput(String(mcpStatus?.port ?? 43828));
    setPortError(null);
  }, [mcpStatus?.port]);

  const handleSavePort = async (e: React.FormEvent) => {
    e.preventDefault();
    const parsed = Number.parseInt(portInput.trim(), 10);
    if (!Number.isFinite(parsed) || parsed < 1024 || parsed > 65535) {
      setPortError(t("settings.portInvalid"));
      return;
    }
    setSavingPort(true);
    setPortError(null);
    const err = await saveMCPPort(parsed);
    setSavingPort(false);
    if (err) {
      setPortError(err);
    }
  };

  const handleRevoke = async (id: string) => {
    setRevokingId(id);
    try {
      await revokeMCPClient(id);
    } finally {
      setRevokingId(null);
    }
  };

  const activePortError = portError || mcpStatus?.error || null;
  const clients = mcpStatus?.clients ?? [];

  return (
    <section className="space-y-3 py-4">
      <h3 className="text-xs font-semibold text-primary">
        {t("settings.connectedAppsTitle")}
      </h3>

      {clients.length === 0 ? (
        <div className="text-xs text-secondary">
          {t("settings.pairedClientsEmpty")}
        </div>
      ) : (
        <ul className="divide-y divide-border rounded-lg border border-border bg-app/50">
          {clients.map((client) => (
            <li
              key={client.id}
              className="flex items-center justify-between gap-3 px-3 py-2"
            >
              <div className="min-w-0">
                <div className="truncate text-xs font-medium text-primary">
                  {client.name}
                </div>
                <div className="text-[11px] text-secondary">
                  {t("settings.pairedOn", {
                    date: formatDate(client.createdAt, locale),
                  })}
                </div>
              </div>
              <button
                type="button"
                disabled={revokingId === client.id}
                onClick={() => void handleRevoke(client.id)}
                className="rounded-md px-2 py-1 text-xs font-medium text-secondary hover:bg-danger-bg hover:text-danger disabled:opacity-50 cursor-pointer"
              >
                {t("settings.revoke")}
              </button>
            </li>
          ))}
        </ul>
      )}

      <form
        onSubmit={(e) => void handleSavePort(e)}
        className="flex items-center gap-2"
      >
        <label
          htmlFor="settings-mcp-port"
          className="text-xs text-secondary shrink-0"
        >
          {t("settings.portLabel")}
        </label>
        <div
          dir="ltr"
          className="flex flex-1 items-center rounded-lg border border-border bg-app px-2.5 py-1.5 text-xs focus-within:ring-2 focus-within:ring-accent"
        >
          <span className="font-mono text-secondary select-none">
            127.0.0.1:
          </span>
          <input
            id="settings-mcp-port"
            type="number"
            min={1024}
            max={65535}
            value={portInput}
            onChange={(e) => setPortInput(e.target.value)}
            className="ms-1 w-full bg-transparent font-mono text-primary focus:outline-none"
          />
        </div>
        <button
          type="submit"
          disabled={savingPort}
          className="rounded-lg bg-accent px-3 py-1.5 text-xs font-semibold text-accent-label hover:bg-accent-hover disabled:opacity-50 cursor-pointer"
        >
          {savingPort ? t("settings.savingPort") : t("settings.savePort")}
        </button>
      </form>

      {activePortError ? (
        <div
          role="alert"
          className="flex items-start gap-2 rounded-lg border border-danger-border bg-danger-bg px-3 py-2 text-xs text-danger select-text"
        >
          <AlertCircle size={14} className="mt-0.5 shrink-0" />
          <span>{activePortError}</span>
        </div>
      ) : mcpStatus?.running ? (
        <div className="flex items-center gap-1.5 text-[11px] text-secondary">
          <CheckCircle2 size={12} className="text-accent shrink-0" />
          <span className="font-mono select-text" dir="ltr">
            {t("settings.portRunning", {
              url: mcpStatus.url,
            })}
          </span>
        </div>
      ) : null}

      {appInfo?.version && (
        <div className="pt-1 text-[11px] text-secondary/70" dir="ltr">
          {appInfo.name} v{appInfo.version}
        </div>
      )}
    </section>
  );
}
