-- Runs once, when the database is created. Migrations only grant rights to these roles.
\set app_password `cat /run/secrets/app_password`
\set admin_password `cat /run/secrets/admin_password`
CREATE ROLE vitalsink_app LOGIN PASSWORD :'app_password';
CREATE ROLE vitalsink_admin LOGIN PASSWORD :'admin_password';
