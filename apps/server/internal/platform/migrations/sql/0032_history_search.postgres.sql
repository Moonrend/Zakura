CREATE FUNCTION zakura_history_text(kind text, payload text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
  SELECT CASE kind
    WHEN 'user_message' THEN p->>'content'
    WHEN 'assistant_message' THEN p->>'content'
    WHEN 'tool_call_start' THEN trim(coalesce(p->>'name','') || ' ' || coalesce(p->>'title','') || ' ' || coalesce(p->>'arguments',''))
    WHEN 'tool_call_args' THEN p->>'arguments'
    WHEN 'tool_call_result' THEN trim(coalesce(p->>'name','') || ' ' || coalesce(p->>'resultText','') || ' ' || coalesce(p->>'diffs',''))
    WHEN 'run_error' THEN coalesce(p->>'message',p->>'error')
    WHEN 'context_compacted' THEN p->>'summary'
  END FROM (SELECT payload::jsonb AS p) doc
$$;
-- statement-breakpoint
DO $$ DECLARE ext_schema text; BEGIN
  SELECT n.nspname INTO ext_schema FROM pg_extension e JOIN pg_namespace n ON n.oid=e.extnamespace WHERE e.extname='pg_trgm';
  IF ext_schema IS NOT NULL THEN
    EXECUTE format($idx$CREATE INDEX cloud_history_events_trgm ON cloud_agent_events USING gin (zakura_history_text(type,payload_json) %I.gin_trgm_ops) WHERE type IN ('user_message','assistant_message','tool_call_start','tool_call_args','tool_call_result','run_error','context_compacted')$idx$,ext_schema);
    EXECUTE format($idx$CREATE INDEX gateway_history_events_trgm ON gateway_events USING gin (zakura_history_text(type,payload_json) %I.gin_trgm_ops) WHERE type IN ('user_message','assistant_message','tool_call_start','tool_call_args','tool_call_result','run_error','context_compacted')$idx$,ext_schema);
    EXECUTE format($idx$CREATE INDEX cloud_history_title_trgm ON cloud_agent_sessions USING gin (title %I.gin_trgm_ops)$idx$,ext_schema);
    EXECUTE format($idx$CREATE INDEX gateway_history_title_trgm ON gateway_sessions USING gin (title %I.gin_trgm_ops)$idx$,ext_schema);
  END IF;
END $$;
