-- Fixture: pre-request database state for the payment-service demo cases (roadmap D05).
-- Synthetic data only. Loaded after the service's migrations into a TEMPLATE database; every
-- case and every repeat runs on its own clone (CREATE DATABASE ... TEMPLATE, design doc §33.6).
-- Balances are integer minor units.

INSERT INTO customers (id, name, status) VALUES
    ('cus_p1',     'Payer One',        'active'),
    ('cus_p2',     'Payer Two',        'active'),
    ('cus_eur',    'Euro Payer',       'active'),
    ('cus_closed', 'Closed Payer',     'closed'),
    ('cus_noacct', 'No Account Payer', 'active');

INSERT INTO accounts (id, customer_id, currency, balance) VALUES
    ('acc_p1',     'cus_p1',     'USD', 100000),
    ('acc_p2',     'cus_p2',     'USD', 200),
    ('acc_eur',    'cus_eur',    'EUR', 5000),
    ('acc_closed', 'cus_closed', 'USD', 5000);
