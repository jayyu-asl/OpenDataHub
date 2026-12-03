SET @odh_target_intent_retry_count = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE target_intent ADD COLUMN retry_count integer NOT NULL DEFAULT 0', 'SELECT 1') FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'target_intent' AND COLUMN_NAME = 'retry_count');
PREPARE odh_target_intent_retry_count_stmt FROM @odh_target_intent_retry_count;
EXECUTE odh_target_intent_retry_count_stmt;
DEALLOCATE PREPARE odh_target_intent_retry_count_stmt;
