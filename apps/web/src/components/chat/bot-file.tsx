"use client";
import { useEffect, useState } from "react";
import { getSession } from "@/lib/api";
import { toast } from "sonner";

export function BotFile({agentId,file}: {agentId:string;file:{id:string;name:string;mime?:string}}) {
  const [preview,setPreview] = useState("");
  const url = `/api/zakurabot/agents/${encodeURIComponent(agentId)}/files/${encodeURIComponent(file.id)}`;
  async function load(url:string,signal?:AbortSignal) {
    const token = getSession();
    const response = await fetch(url,{headers:token ? {Authorization:`Bearer ${token}`} : {},signal});
    if (!response.ok) throw new Error("附件下载失败");
    return URL.createObjectURL(await response.blob());
  }
  useEffect(() => {
    setPreview("");
    if (!file.mime?.startsWith("image/")) return;
    const controller = new AbortController(); let objectUrl = "";
    void load(url,controller.signal).then(value => { if(controller.signal.aborted) URL.revokeObjectURL(value); else {objectUrl=value;setPreview(value);} }).catch(() => {});
    return () => { controller.abort(); if(objectUrl) URL.revokeObjectURL(objectUrl); };
  },[url,file.mime]);
  return <button type="button" className="max-w-64 overflow-hidden rounded-xl bg-muted p-2 text-sm" onClick={async () => {
    try {const href=preview || await load(url);const link=document.createElement("a");link.href=href;link.download=file.name;link.click();if(!preview) window.setTimeout(()=>URL.revokeObjectURL(href),1000);} catch {toast.error("附件下载失败");}
  }}>{preview && <img src={preview} alt="" className="mb-1 max-h-56 object-contain"/>}{file.name}</button>;
}
