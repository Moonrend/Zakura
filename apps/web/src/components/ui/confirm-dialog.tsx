"use client";

import { createContext, useCallback, useContext, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

type ConfirmOptions = {
  title: string;
  description?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  destructive?: boolean;
};

type ConfirmRequest = ConfirmOptions & {
  resolve: (confirmed: boolean) => void;
};

type ConfirmContextValue = {
  confirm: (options: ConfirmOptions) => Promise<boolean>;
};

const ConfirmContext = createContext<ConfirmContextValue | null>(null);

export function ConfirmDialogProvider({ children }: { children: React.ReactNode }) {
  const [request, setRequest] = useState<ConfirmRequest | null>(null);
  // The closing dialog keeps showing the question it asked while it animates out.
  const [shown, setShown] = useState<ConfirmOptions | null>(null);
  const requestRef = useRef<ConfirmRequest | null>(null);

  const finish = useCallback((confirmed: boolean) => {
    const current = requestRef.current;
    requestRef.current = null;
    setRequest(null);
    current?.resolve(confirmed);
  }, []);

  const confirm = useCallback((options: ConfirmOptions) => {
    return new Promise<boolean>((resolve) => {
      const next = { ...options, resolve };
      requestRef.current = next;
      setRequest(next);
      setShown(options);
    });
  }, []);

  return (
    <ConfirmContext.Provider value={{ confirm }}>
      {children}
      <Dialog open={Boolean(request)} onOpenChange={(open) => !open && finish(false)}>
        <DialogContent size="sm">
          <DialogHeader>
            <DialogTitle className="pr-7 wrap-anywhere">{shown?.title}</DialogTitle>
            {shown?.description ? (
              <DialogDescription className="wrap-anywhere">{shown.description}</DialogDescription>
            ) : null}
          </DialogHeader>
          <DialogFooter>
            <Button variant="secondary" onClick={() => finish(false)}>
              {shown?.cancelLabel ?? "取消"}
            </Button>
            <Button
              variant={shown?.destructive === false ? "primary" : "destructive"}
              onClick={() => finish(true)}
            >
              {shown?.confirmLabel ?? "确定"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </ConfirmContext.Provider>
  );
}

export function useConfirmDialog() {
  const context = useContext(ConfirmContext);
  if (!context) {
    throw new Error("useConfirmDialog must be used inside ConfirmDialogProvider");
  }
  return context;
}
