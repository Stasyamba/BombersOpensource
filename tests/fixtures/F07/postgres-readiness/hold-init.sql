-- Keep the real PostgreSQL 18 initialization server available only over its
-- Unix socket beyond the former three-sample readiness window.
SELECT pg_sleep(20);
CREATE TABLE f07_readiness_marker (value integer NOT NULL);
INSERT INTO f07_readiness_marker VALUES (1);
