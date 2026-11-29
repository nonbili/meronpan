export async function invoke<T>(
  command: string,
  payload: unknown = {},
): Promise<T> {
  const wailsApp = (window as any).go?.main?.App;
  if (!wailsApp?.Invoke) {
    throw new Error(
      `Meronpan backend unavailable (no Wails bindings) for command "${command}"`,
    );
  }
  return wailsApp.Invoke(command, payload);
}

export function subscribeEvent(
  name: string,
  handler: (payload: unknown) => void,
): () => void {
  const eventsOn = (window as any).runtime?.EventsOn;
  const off = eventsOn?.(name, handler);
  return typeof off === "function" ? off : () => {};
}
