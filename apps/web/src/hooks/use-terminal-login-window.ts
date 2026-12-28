"use client";

import { useEffect, useState } from "react";
import { prepareOauthTab } from "@/lib/mcp-oauth";

/** Reserve a popup during the login click, before the lazy import and ticket request. */
export function useTerminalLoginWindow(open: boolean) {
  const [popup] = useState(() => {
    let tab: Window | null = null;
    let timer: number | undefined;
    let reserve = true;
    function cancel() {
      window.clearTimeout(timer);
      if (tab && !tab.closed) tab.close();
      tab = null;
    }
    return {
      cancel,
      prepare(immediate = reserve) {
        cancel();
        reserve = immediate;
        // Interactive menus may never produce a URL. Keep the terminal in front for those.
        if (!immediate) return;
        try {
          tab = prepareOauthTab();
          if (!tab) return;
          tab.opener = null;
          tab.document.title = "终端登录";
          tab.document.body.textContent = "正在等待登录地址… 如需选择登录方式，请返回终端操作。";
          timer = window.setTimeout(cancel, 45_000);
        } catch {
          cancel();
        }
      },
      navigate(href: string) {
        window.clearTimeout(timer);
        const target = tab;
        tab = null;
        try {
          if (!target) window.open(href, "_blank", "noopener,noreferrer");
          else if (!target.closed) target.location.replace(href);
        } catch {
          // Popup policies must not interrupt PTY output. The header retains the link.
        }
      },
    };
  });
  useEffect(() => {
    if (open) return popup.cancel;
  }, [open, popup]);
  return popup;
}
