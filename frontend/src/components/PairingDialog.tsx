import { useValue } from "@legendapp/state/react";
import { Trans, useTranslation } from "../lib/i18n";
import { pendingPairings$, resolvePairing } from "../states/mcp";

function formatPairingCode(code: string): string {
  if (code.length === 6) return `${code.slice(0, 3)} ${code.slice(3)}`;
  return code;
}

export function PairingDialog() {
  const { t } = useTranslation();
  const pending = useValue(pendingPairings$);
  const prompt = pending[0] ?? null;
  if (!prompt) return null;

  const title = t("pairing.title", { client: prompt.clientName });

  return (
    <div
      role="alertdialog"
      aria-modal="true"
      aria-label={title}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4"
    >
      <div className="w-full max-w-xs rounded-2xl border border-border bg-surface p-5 shadow-xl">
        <h2 className="text-sm font-semibold text-primary">{title}</h2>
        <p className="mt-1.5 text-xs leading-relaxed text-secondary">
          <Trans
            i18nKey="pairing.body"
            values={{ client: prompt.clientName }}
            components={{
              strong: <span className="font-medium text-primary" />,
            }}
          />
        </p>
        <div
          dir="ltr"
          className="mt-3 rounded-xl border border-border bg-app px-3 py-2.5 text-center font-mono text-xl font-semibold tracking-widest text-primary"
        >
          {formatPairingCode(prompt.code)}
        </div>
        <div className="mt-4 flex justify-end gap-2">
          <button
            type="button"
            onClick={() => void resolvePairing(prompt.id, false)}
            className="rounded-lg px-3 py-1.5 text-xs font-medium text-secondary hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
          >
            {t("pairing.deny")}
          </button>
          <button
            type="button"
            onClick={() => void resolvePairing(prompt.id, true)}
            className="rounded-lg bg-accent px-3.5 py-1.5 text-xs font-semibold text-accent-label hover:bg-accent-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
          >
            {t("pairing.allow")}
          </button>
        </div>
      </div>
    </div>
  );
}
