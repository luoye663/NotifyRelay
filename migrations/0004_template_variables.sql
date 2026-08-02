ALTER TABLE message_templates
ADD COLUMN variable_definitions_json TEXT NOT NULL DEFAULT '[]'
CHECK (json_valid(variable_definitions_json));
