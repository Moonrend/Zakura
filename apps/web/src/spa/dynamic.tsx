import {
  Suspense,
  lazy,
  type ComponentType,
  type ReactNode,
} from "react";

export interface DynamicOptions {
  ssr?: boolean;
  loading?: () => ReactNode;
}

type LoaderResult<P> = ComponentType<P> | { default: ComponentType<P> };

export default function dynamic<P extends object = Record<string, unknown>>(
  loader: () => Promise<LoaderResult<P>>,
  options?: DynamicOptions,
): ComponentType<P> {
  const LazyComp = lazy(async () => {
    const mod = await loader();
    if (
      typeof mod === "object" &&
      mod !== null &&
      "default" in mod &&
      typeof mod.default === "function"
    ) {
      return { default: mod.default };
    }
    return { default: mod as ComponentType<P> };
  });

  const Loading = options?.loading;

  function DynamicWrapper(props: P) {
    return (
      <Suspense fallback={Loading ? <Loading /> : null}>
        <LazyComp {...props} />
      </Suspense>
    );
  }

  return DynamicWrapper;
}
