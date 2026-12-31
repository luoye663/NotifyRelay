-- 仅更新初始组名，保留用户改名和已被其他组占用的英文名称。
UPDATE agent_groups SET name='Default group'
WHERE id='default' AND name='默认组'
  AND NOT EXISTS (SELECT 1 FROM agent_groups WHERE name='Default group');
