-- Successful PSA public-API answers, kept so each cert is looked up from PSA
-- at most once. PSA allows 100 calls per key per day and a slab's cert data
-- does not change. Errors and quota replies are never stored.
CREATE TABLE psa_cert_cache (
 cert_number TEXT PRIMARY KEY,
 cert_info JSONB,
 front_image_url TEXT,
 back_image_url TEXT,
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

DO $$
BEGIN
 ALTER TABLE public.psa_cert_cache ENABLE ROW LEVEL SECURITY;
 REVOKE ALL ON TABLE public.psa_cert_cache FROM PUBLIC;
 IF EXISTS(SELECT 1 FROM pg_roles WHERE rolname='service_role') THEN
  CREATE POLICY "service role bypass" ON public.psa_cert_cache TO service_role USING (true) WITH CHECK (true);
  GRANT ALL ON TABLE public.psa_cert_cache TO service_role;
 END IF;
 IF EXISTS(SELECT 1 FROM pg_roles WHERE rolname='anon') THEN
  REVOKE ALL ON TABLE public.psa_cert_cache FROM anon;
 END IF;
 IF EXISTS(SELECT 1 FROM pg_roles WHERE rolname='authenticated') THEN
  REVOKE ALL ON TABLE public.psa_cert_cache FROM authenticated;
 END IF;
END $$;
