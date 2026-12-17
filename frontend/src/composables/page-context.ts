import { onActivated, onBeforeUnmount, onDeactivated, onMounted } from 'vue';
import { useRoute } from 'vue-router';

export type PageContextProvider = () => Api.AI.PageContextEnvelope | null;

type ToolResultListener = (tool: string, result: unknown, isCurrent: () => boolean) => void;
type PrepareRun = (queued: boolean) => ToolResultListener;

let activeProvider: { token: symbol; provider: PageContextProvider; prepare?: PrepareRun } | null = null;

export function registerPageContextProvider(provider: PageContextProvider, prepare?: PrepareRun) {
  const token = Symbol('page-context-provider');
  activeProvider = { token, provider, prepare };
  return () => {
    if (activeProvider?.token === token) activeProvider = null;
  };
}

export function capturePageContext(): Api.AI.PageContextEnvelope | undefined {
  const snapshot = activeProvider?.provider();
  if (!snapshot) return undefined;
  return structuredClone(snapshot);
}

// Bind tool feedback to the provider instance that supplied this Run's snapshot.
export function preparePageContextRun(snapshot: Api.AI.PageContextEnvelope | undefined, queued: boolean) {
  const owner = activeProvider;
  if (!snapshot || !owner?.prepare) return;
  const receive = owner.prepare(queued);
  return (tool: string, result: unknown) =>
    receive(
      tool,
      result,
      () =>
        activeProvider === owner &&
        owner.provider()?.resource_refs?.[0]?.resource_id === snapshot.resource_refs?.[0]?.resource_id
    );
}

export function usePageContextProvider(provider: PageContextProvider, prepare?: PrepareRun) {
  const route = useRoute();
  let unregister: (() => void) | undefined;
  const routeBoundProvider: PageContextProvider = () => {
    const snapshot = provider();
    if (!snapshot || snapshot.route_name !== String(route.name || '')) return null;
    return snapshot;
  };
  const register = () => {
    unregister?.();
    unregister = registerPageContextProvider(routeBoundProvider, prepare);
  };
  const remove = () => {
    unregister?.();
    unregister = undefined;
  };
  onMounted(register);
  onActivated(register);
  onDeactivated(remove);
  onBeforeUnmount(remove);
}
