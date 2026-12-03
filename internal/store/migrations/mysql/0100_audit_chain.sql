SET @odh_audit_chain_present := (
    SELECT COUNT(*)
    FROM information_schema.statistics
    WHERE table_schema = DATABASE()
      AND table_name = 'management_audit'
      AND index_name = 'management_audit_prev_hash'
);

SET @odh_audit_chain_statement := IF(@odh_audit_chain_present = 0,
    'CREATE UNIQUE INDEX management_audit_prev_hash ON management_audit (prev_hash)',
    'SELECT 1');

PREPARE odh_audit_chain FROM @odh_audit_chain_statement;

EXECUTE odh_audit_chain;

DEALLOCATE PREPARE odh_audit_chain;
