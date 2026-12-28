-- A login belongs to its owner unless the mandal is known to have created it.
ALTER TABLE memberships ALTER COLUMN managed_login SET DEFAULT false;
