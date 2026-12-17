import {
  Component,
  Suspense,
  lazy,
  useEffect,
  useMemo,
  type ComponentType,
  type ErrorInfo,
  type ReactNode,
} from "react";
import AppError from "@/app/error";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  RedirectError,
  RouteParamsProvider,
  usePathname,
  useRouter,
  useSearchParams,
  type RouteParams,
} from "./navigation";

type PageModule = { default: ComponentType };
type LayoutComponent = ComponentType<{ children: ReactNode }>;
type LayoutModule = { default: LayoutComponent };

interface CompiledRoute {
  key: string;
  dir: string;
  segments: string[];
  score: number;
  Component: ComponentType;
  layouts: LayoutComponent[];
}

const pageLoaders = import.meta.glob<PageModule>("../app/**/page.tsx");
const layoutModules = import.meta.glob<LayoutModule>("../app/**/layout.tsx", {
  eager: true,
});

function normalizePathname(raw: string): string {
  if (!raw || raw === "/") return "/";
  const trimmed = raw.replace(/\/+$/, "");
  return trimmed || "/";
}

function splitSegments(path: string): string[] {
  const norm = normalizePathname(path);
  if (norm === "/") return [];
  return norm.slice(1).split("/").filter(Boolean);
}

const layoutByDir = new Map<string, LayoutComponent>();
for (const [file, mod] of Object.entries(layoutModules)) {
  if (file === "../app/layout.tsx") continue;
  const dir = file.replace(/^\.\.\/app\//, "").replace(/\/layout\.tsx$/, "");
  if (mod?.default) {
    layoutByDir.set(dir, mod.default);
  }
}

const compiledRoutes: CompiledRoute[] = Object.entries(pageLoaders)
  .map(([file, loader]) => {
    const rel = file.replace(/^\.\.\/app\//, "");
    const dir = rel === "page.tsx" ? "" : rel.replace(/\/page\.tsx$/, "");
    const segments = dir ? dir.split("/") : [];
    // Static segments get higher score than dynamic [param] segments
    let score = 0;
    for (const seg of segments) {
      score = score * 4 + (seg.startsWith("[") && seg.endsWith("]") ? 1 : 3);
    }

    const layouts: LayoutComponent[] = [];
    if (dir) {
      const parts = dir.split("/");
      for (let i = 1; i <= parts.length; i++) {
        const prefix = parts.slice(0, i).join("/");
        const layout = layoutByDir.get(prefix);
        if (layout) layouts.push(layout);
      }
    }

    return {
      key: file,
      dir,
      segments,
      score,
      Component: lazy(loader),
      layouts,
    };
  })
  .sort((a, b) => {
    if (a.segments.length !== b.segments.length) {
      return b.segments.length - a.segments.length;
    }
    return b.score - a.score;
  });

const LEGACY_REDIRECTS: Array<{
  pattern: string[];
  buildDestination: (params: Record<string, string>) => string;
}> = [
  { pattern: ["dashboard", "connect"], buildDestination: () => "/dashboard/spaces" },
  { pattern: ["dashboard", "agents"], buildDestination: () => "/dashboard/spaces" },
  { pattern: ["dashboard", "connections"], buildDestination: () => "/dashboard/spaces" },
  { pattern: ["dashboard", "agents", "connect"], buildDestination: () => "/dashboard/spaces" },
  { pattern: ["dashboard", "web-search"], buildDestination: () => "/dashboard/plugins?category=web" },
  { pattern: ["dashboard", "web-fetch"], buildDestination: () => "/dashboard/plugins?category=web" },
  { pattern: ["dashboard", "import"], buildDestination: () => "/dashboard/plugins?category=mcp&add=1" },
  { pattern: ["dashboard", "mcp-store"], buildDestination: () => "/dashboard/plugins?category=mcp" },
  {
    pattern: ["dashboard", "agents", "[id]", "workspace"],
    buildDestination: (p) => `/dashboard/spaces`,
  },
  {
    pattern: ["dashboard", "agents", "[id]", "files"],
    buildDestination: (p) => `/dashboard/spaces`,
  },
  {
    pattern: ["dashboard", "agents", "[id]", "web-search"],
    buildDestination: () => `/dashboard/plugins?category=web`,
  },
  {
    pattern: ["dashboard", "agents", "[id]", "web-fetch"],
    buildDestination: () => `/dashboard/plugins?category=web`,
  },
];

function matchSegments(
  pattern: string[],
  actual: string[],
): Record<string, string> | null {
  if (pattern.length !== actual.length) return null;
  const params: Record<string, string> = {};
  for (let i = 0; i < pattern.length; i++) {
    const pat = pattern[i];
    const seg = actual[i];
    if (pat.startsWith("[") && pat.endsWith("]")) {
      const paramName = pat.slice(1, -1);
      try {
        params[paramName] = decodeURIComponent(seg);
      } catch {
        params[paramName] = seg;
      }
    } else if (pat !== seg) {
      return null;
    }
  }
  return params;
}

function resolveLegacyRedirect(pathname: string): string | null {
  const actual = splitSegments(pathname);
  for (const rule of LEGACY_REDIRECTS) {
    const params = matchSegments(rule.pattern, actual);
    if (params) return rule.buildDestination(params);
  }
  return null;
}

function matchRoute(
  pathname: string,
): { route: CompiledRoute; params: RouteParams } | null {
  const actual = splitSegments(pathname);
  for (const route of compiledRoutes) {
    const params = matchSegments(route.segments, actual);
    if (params) return { route, params };
  }
  return null;
}

function RedirectTrigger({ to }: { to: string }) {
  const router = useRouter();
  useEffect(() => {
    router.replace(to);
  }, [router, to]);
  return <PageLoading />;
}

class RedirectAndErrorBoundary extends Component<
  { resetKey: string; children: ReactNode },
  { error: Error | null }
> {
  state: { error: Error | null } = { error: null };

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  override componentDidUpdate(prevProps: { resetKey: string }) {
    if (prevProps.resetKey !== this.props.resetKey && this.state.error) {
      this.setState({ error: null });
    }
  }

  override componentDidCatch(error: Error, _info: ErrorInfo) {
    if (error instanceof RedirectError) return;
  }

  override render() {
    const { error } = this.state;
    if (error instanceof RedirectError) {
      return <RedirectTrigger to={error.destination} />;
    }
    if (error) {
      return (
        <AppError
          error={error}
          reset={() => this.setState({ error: null })}
        />
      );
    }
    return this.props.children;
  }
}

function NotFoundView() {
  const router = useRouter();
  return (
    <div className="mx-auto flex min-h-[60vh] max-w-md flex-col items-center justify-center gap-3 px-6 text-center">
      <p className="font-mono text-xs text-muted-foreground">404</p>
      <h1 className="font-heading text-xl font-semibold tracking-tight">
        页面不存在
      </h1>
      <p className="text-sm text-muted-foreground">
        所访问的地址不存在或已被移除。
      </p>
      <button
        type="button"
        onClick={() => router.replace("/")}
        className="mt-2 inline-flex h-8 items-center justify-center rounded-md border bg-background px-3 text-xs font-medium hover:bg-accent"
      >
        返回首页
      </button>
    </div>
  );
}

export function SpaRouteOutlet() {
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const resetKey = `${pathname}?${searchParams.toString()}`;

  const legacyRedirect = useMemo(
    () => resolveLegacyRedirect(pathname),
    [pathname],
  );
  const matched = useMemo(() => matchRoute(pathname), [pathname]);

  if (legacyRedirect) {
    const qs = searchParams.toString();
    const target =
      qs && !legacyRedirect.includes("?")
        ? `${legacyRedirect}?${qs}`
        : legacyRedirect;
    return <RedirectTrigger to={target} />;
  }

  if (!matched) {
    return <NotFoundView />;
  }

  const PageComponent = matched.route.Component;
  let tree: ReactNode = (
    <Suspense fallback={<PageLoading />}>
      <PageComponent />
    </Suspense>
  );

  for (let i = matched.route.layouts.length - 1; i >= 0; i--) {
    const LayoutComp = matched.route.layouts[i];
    tree = <LayoutComp>{tree}</LayoutComp>;
  }

  return (
    <RouteParamsProvider params={matched.params}>
      <RedirectAndErrorBoundary resetKey={resetKey}>
        {tree}
      </RedirectAndErrorBoundary>
    </RouteParamsProvider>
  );
}
