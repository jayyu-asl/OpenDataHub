SET @odh_target_intent_command = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE target_intent ADD COLUMN command text', 'SELECT 1') FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'target_intent' AND COLUMN_NAME = 'command');
PREPARE odh_target_intent_command_stmt FROM @odh_target_intent_command;
EXECUTE odh_target_intent_command_stmt;
DEALLOCATE PREPARE odh_target_intent_command_stmt;
SET @odh_target_intent_stdin = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE target_intent ADD COLUMN stdin text', 'SELECT 1') FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'target_intent' AND COLUMN_NAME = 'stdin');
PREPARE odh_target_intent_stdin_stmt FROM @odh_target_intent_stdin;
EXECUTE odh_target_intent_stdin_stmt;
DEALLOCATE PREPARE odh_target_intent_stdin_stmt;
