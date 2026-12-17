import {
  createContext,
  startTransition,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";

export type RouteParams = Record<string, string | string[]>;

export interface NavigateOptions {
  scroll?: boolean;
}

export interface AppRouterInstance {
  push: (href: string, options?: NavigateOptions) => void;
  replace: (href: string, options?: NavigateOptions) => void;
  back: () => void;
  forward: () => void;
  refresh: () => void;
  prefetch: (href: string) => void;
}

export class ReadonlyURLSearchParams extends URLSearchParams {
  override append(): never {
    throw new Error("URLSearchParams is read-only");
  }
  override delete(): never {
    throw new Error("URLSearchParams is read-only");
  }
  override set(): never {
    throw new Error("URLSearchParams is read-only");
  }
  override sort(): never {
    throw new Error("URLSearchParams is read-only");
  }
}

export class RedirectError extends Error {
  readonly destination: string;
  constructor(destination: string) {
    super(`REDIRECT:${destination}`);
    this.name = "RedirectError";
    this.destination = destination;
  }
}

interface LocationState {
  pathname: string;
  search: string;
  hash: string;
  refreshTick: number;
}

interface NavigationContextValue {
  pathname: string;
  search: string;
  hash: string;
  refreshTick: number;
  router: AppRouterInstance;
}

const NavigationContext = createContext<NavigationContextValue | null>(null);
const ParamsContext = createContext<RouteParams>({});

function readWindowLocation(): Omit<LocationState, "refreshTick"> {
  if (typeof window === "undefined") {
    return { pathname: "/", search: "", hash: "" };
  }
  return {
    pathname: window.location.pathname || "/",
    search: window.location.search || "",
    hash: window.location.hash || "",
  };
}

export function NavigationProvider({ children }: { children: ReactNode }) {
  const [loc, setLoc] = useState<LocationState>(() => ({
    ...readWindowLocation(),
    refreshTick: 0,
  }));

  useEffect(() => {
    const onPopState = () => {
      startTransition(() => {
        setLoc((prev) => ({
          ...readWindowLocation(),
          refreshTick: prev.refreshTick,
        }));
      });
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  const navigate = useCallback(
    (href: string, mode: "push" | "replace", options?: NavigateOptions) => {
      if (typeof window === "undefined") return;
      if (/^[a-zA-Z][a-zA-Z\d+\-.]*:/.test(href)) {
        const parsed = new URL(href, window.location.href);
        if (parsed.origin !== window.location.origin) {
          if (mode === "replace") window.location.replace(href);
          else window.location.assign(href);
          return;
        }
      }
      const target = new URL(href, window.location.href);
      const nextUrl = `${target.pathname}${target.search}${target.hash}`;
      const samePathAndQuery =
        target.pathname === window.location.pathname &&
        target.search === window.location.search;

      if (mode === "replace") {
        window.history.replaceState(null, "", nextUrl);
      } else {
        window.history.pushState(null, "", nextUrl);
      }

      startTransition(() => {
        setLoc((prev) => ({
          pathname: target.pathname,
          search: target.search,
          hash: target.hash,
          refreshTick: prev.refreshTick,
        }));
      });

      if (options?.scroll !== false && !samePathAndQuery) {
        if (target.hash) {
          const el = document.getElementById(target.hash.slice(1));
          if (el) {
            el.scrollIntoView();
            return;
          }
        }
        window.scrollTo(0, 0);
      }
    },
    [],
  );

  const router = useMemo<AppRouterInstance>(
    () => ({
      push: (href, options) => navigate(href, "push", options),
      replace: (href, options) => navigate(href, "replace", options),
      back: () => {
        if (typeof window !== "undefined") window.history.back();
      },
      forward: () => {
        if (typeof window !== "undefined") window.history.forward();
      },
      refresh: () => {
        startTransition(() => {
          setLoc((prev) => ({ ...prev, refreshTick: prev.refreshTick + 1 }));
        });
      },
      prefetch: () => {
        // Pure static SPA chunks are prefetched on demand by Vite/browser cache.
      },
    }),
    [navigate],
  );

  const value = useMemo<NavigationContextValue>(
    () => ({
      pathname: loc.pathname,
      search: loc.search,
      hash: loc.hash,
      refreshTick: loc.refreshTick,
      router,
    }),
    [loc.pathname, loc.search, loc.hash, loc.refreshTick, router],
  );

  return (
    <NavigationContext.Provider value={value}>
      {children}
    </NavigationContext.Provider>
  );
}

export function RouteParamsProvider({
  params,
  children,
}: {
  params: RouteParams;
  children: ReactNode;
}) {
  return <ParamsContext.Provider value={params}>{children}</ParamsContext.Provider>;
}

export function useRouter(): AppRouterInstance {
  const ctx = useContext(NavigationContext);
  if (!ctx) {
    throw new Error("useRouter must be used inside NavigationProvider");
  }
  return ctx.router;
}

export function usePathname(): string {
  const ctx = useContext(NavigationContext);
  if (!ctx) {
    return typeof window !== "undefined" ? window.location.pathname : "/";
  }
  return ctx.pathname;
}

export function useSearchParams(): ReadonlyURLSearchParams {
  const ctx = useContext(NavigationContext);
  const search = ctx
    ? ctx.search
    : typeof window !== "undefined"
      ? window.location.search
      : "";
  return useMemo(() => new ReadonlyURLSearchParams(search), [search]);
}

export function useParams<T extends RouteParams = Record<string, string>>(): T {
  return useContext(ParamsContext) as T;
}

export function redirect(url: string): never {
  throw new RedirectError(url);
}
