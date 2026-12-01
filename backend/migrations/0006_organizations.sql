-- P2-21 access control (design §8, §18.1, §18.2, DEC-068): organizations are the tenant boundary;
-- a project belongs to one; a user's role is its membership in that organization.
CREATE TABLE organizations (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE memberships (
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    user_id         TEXT NOT NULL REFERENCES users(id),
    role            TEXT NOT NULL CHECK (role IN ('viewer', 'developer', 'admin')),
    -- §18.2: creating a GitHub PR needs an explicit grant on top of the role.
    can_create_pr   BOOLEAN NOT NULL DEFAULT false,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, user_id)
);
CREATE INDEX memberships_by_user ON memberships (user_id);

-- Every existing project goes to the default organization, and every existing user keeps its
-- role there, so a one-project install keeps working. New projects default to it as well.
INSERT INTO organizations (id, name) VALUES ('org_default', 'default');
ALTER TABLE projects ADD COLUMN organization_id TEXT NOT NULL DEFAULT 'org_default' REFERENCES organizations(id);
CREATE INDEX projects_by_organization ON projects (organization_id);
INSERT INTO memberships (organization_id, user_id, role)
    SELECT 'org_default', id, role FROM users WHERE role IN ('viewer', 'developer', 'admin');
