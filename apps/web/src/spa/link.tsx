import {
  forwardRef,
  type AnchorHTMLAttributes,
  type MouseEvent,
} from "react";
import { useRouter } from "./navigation";

export interface LinkProps extends Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "href"> {
  href: string | { pathname?: string; search?: string; hash?: string };
  replace?: boolean;
  scroll?: boolean;
  prefetch?: boolean;
}

function formatHref(href: LinkProps["href"]): string {
  if (typeof href === "string") return href;
  const pathname = href.pathname ?? "";
  const search = href.search
    ? href.search.startsWith("?")
      ? href.search
      : `?${href.search}`
    : "";
  const hash = href.hash
    ? href.hash.startsWith("#")
      ? href.hash
      : `#${href.hash}`
    : "";
  return `${pathname}${search}${hash}` || "/";
}

const Link = forwardRef<HTMLAnchorElement, LinkProps>(function Link(
  { href, replace, scroll = true, prefetch: _prefetch, onClick, target, ...rest },
  ref,
) {
  const router = useRouter();
  const resolvedHref = formatHref(href);

  const handleClick = (e: MouseEvent<HTMLAnchorElement>) => {
    onClick?.(e);
    if (e.defaultPrevented) return;
    if (
      e.button !== 0 ||
      e.metaKey ||
      e.ctrlKey ||
      e.shiftKey ||
      e.altKey ||
      (target && target !== "_self") ||
      rest.download !== undefined
    ) {
      return;
    }
    if (
      resolvedHref.startsWith("mailto:") ||
      resolvedHref.startsWith("tel:") ||
      resolvedHref.startsWith("javascript:")
    ) {
      return;
    }
    if (resolvedHref.startsWith("#")) {
      return;
    }
    let parsed: URL;
    try {
      parsed = new URL(resolvedHref, window.location.href);
    } catch {
      return;
    }
    if (parsed.origin !== window.location.origin) {
      return;
    }
    e.preventDefault();
    if (replace) {
      router.replace(resolvedHref, { scroll });
    } else {
      router.push(resolvedHref, { scroll });
    }
  };

  return (
    <a
      ref={ref}
      href={resolvedHref}
      target={target}
      onClick={handleClick}
      {...rest}
    />
  );
});

export default Link;
