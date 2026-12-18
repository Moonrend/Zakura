CREATE OR REPLACE FUNCTION zakura_history_text(kind text, payload text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
  SELECT CASE kind
    WHEN 'user_message' THEN p->>'content'
    WHEN 'agent_message' THEN trim(coalesce(p->>'senderName','') || ': ' || coalesce(p->>'content',''))
    WHEN 'assistant_message' THEN p->>'content'
    WHEN 'bot_message' THEN trim(coalesce(p->>'botName','') || ': ' || coalesce(p->>'content',''))
    WHEN 'tool_call_start' THEN trim(coalesce(p->>'name','') || ' ' || coalesce(p->>'title','') || ' ' || coalesce(p->>'arguments',''))
    WHEN 'tool_call_args' THEN p->>'arguments'
    WHEN 'tool_call_result' THEN trim(coalesce(p->>'name','') || ' ' || coalesce(p->>'resultText','') || ' ' || coalesce(p->>'diffs',''))
    WHEN 'run_error' THEN coalesce(p->>'message',p->>'error')
    WHEN 'context_compacted' THEN p->>'summary'
  END FROM (SELECT payload::jsonb AS p) doc
$$;
