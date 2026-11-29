import { useValue } from "@legendapp/state/react";
import { STRINGS } from "../../lib/strings";
import { backends$, selectedEngine$ } from "../../states/engines";
import { setSelectedEngine } from "../../states/translation";
import { EngineMenu } from "../EngineMenu";

export function EngineSection() {
  const backends = useValue(backends$);
  const selectedEngine = useValue(selectedEngine$);

  return (
    <section className="space-y-2 py-4">
      <label
        htmlFor="settings-default-engine"
        className="block text-xs font-semibold text-primary"
      >
        {STRINGS.settings.engineTitle}
      </label>
      <EngineMenu
        id="settings-default-engine"
        ariaLabel={STRINGS.settings.engineTitle}
        backends={backends}
        selectedEngine={selectedEngine}
        onSelect={(id) => void setSelectedEngine(id)}
        fullWidth
        placement="bottom"
      />
    </section>
  );
}
