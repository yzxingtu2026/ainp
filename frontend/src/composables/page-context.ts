import { onActivated, onBeforeUnmount, onDeactivated, onMounted } from 'vue';
import { useRoute } from 'vue-router';
import type { RouteLocationNormalizedLoaded } from 'vue-router';

export type PageContextProvider = () => Api.AI.PageContextEnvelope | null;

type ToolResultListener = (tool: string, result: unknown, isCurrent: () => boolean) => void;
type PrepareRun = (queued: boolean) => ToolResultListener;
type ProviderRegistration = { token: symbol; provider: PageContextProvider; prepare?: PrepareRun };

let activeProvider: ProviderRegistration | null = null;
const snapshotOwners = new WeakMap<Api.AI.PageContextEnvelope, ProviderRegistration>();

export function registerPageContextProvider(provider: PageContextProvider, prepare?: PrepareRun) {
  const token = Symbol('page-context-provider');
  activeProvider = { token, provider, prepare };
  return () => {
    if (activeProvider?.token === token) activeProvider = null;
  };
}

export function capturePageContext(
  route?: Pick<RouteLocationNormalizedLoaded, 'name'>
): Api.AI.PageContextEnvelope | undefined {
  const owner = activeProvider;
  const snapshot = owner?.provider();
  if (owner && snapshot && (!route || snapshot.route_name === String(route.name || ''))) {
    const captured = structuredClone(snapshot);
    snapshotOwners.set(captured, owner);
    return captured;
  }
  const routeName = String(route?.name || '');
  if (!/^[a-z][a-z0-9_.-]{0,63}$/.test(routeName)) return undefined;
  return {
    schema_version: '1.0',
    page_type: routeName.replace(/_/g, '.'),
    route_name: routeName,
    mode: 'list'
  };
}

// Bind tool feedback to the provider instance that supplied this Run's snapshot.
export function preparePageContextRun(snapshot: Api.AI.PageContextEnvelope | undefined, queued: boolean) {
  const owner = snapshot && snapshotOwners.get(snapshot);
  if (!snapshot || !owner?.prepare || owner !== activeProvider) return;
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
