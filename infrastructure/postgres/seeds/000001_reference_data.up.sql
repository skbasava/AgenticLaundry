-- ─── Seed: Reference Data ─────────────────────────────────────────────────────

-- ── Fabric Types ──────────────────────────────────────────────────────────────
INSERT INTO fabric_types (name, code, is_delicate, dry_clean_only, requires_handwash, max_temp_celsius, care_notes) VALUES
    ('Silk',            'SLK', TRUE,  TRUE,  TRUE,  30,  'Handle with extreme care. No machine wash. Professional dry clean only.'),
    ('Cotton',          'CTN', FALSE, FALSE, FALSE, 60,  'Machine washable. Tumble dry low.'),
    ('Wool',            'WOL', TRUE,  FALSE, TRUE,  30,  'Hand wash cold or dry clean. Do not tumble dry.'),
    ('Polyester',       'PLY', FALSE, FALSE, FALSE, 60,  'Machine washable. Low tumble dry.'),
    ('Linen',           'LNN', FALSE, FALSE, FALSE, 60,  'May shrink on first wash. Iron while damp.'),
    ('Cashmere',        'CSH', TRUE,  FALSE, TRUE,  30,  'Hand wash cold only. Lay flat to dry.'),
    ('Denim',           'DNM', FALSE, FALSE, FALSE, 40,  'Turn inside out. Cold wash to preserve colour.'),
    ('Chiffon',         'CHF', TRUE,  TRUE,  FALSE, 30,  'Dry clean recommended. Handle gently.'),
    ('Velvet',          'VLV', TRUE,  TRUE,  FALSE, 30,  'Dry clean only. Do not crush pile.'),
    ('Synthetic Blend', 'SYN', FALSE, FALSE, FALSE, 40,  'Follow care label. Usually machine washable.'),
    ('Leather',         'LTH', TRUE,  TRUE,  FALSE, NULL,'Professional clean only. Never submerge in water.'),
    ('Suede',           'SDE', TRUE,  TRUE,  FALSE, NULL,'Professional dry clean. Protect from moisture.')
ON CONFLICT (code) DO NOTHING;

-- ── Article Categories ────────────────────────────────────────────────────────
INSERT INTO article_categories (name, code, emoji, default_sla_hours, sort_order) VALUES
    ('Shirt',       'SHT', '👔', 24, 1),
    ('Trouser',     'TRS', '👖', 24, 2),
    ('Jacket',      'JKT', '🧥', 48, 3),
    ('Dress',       'DRS', '👗', 48, 4),
    ('Suit',        'SUT', '🤵', 72, 5),
    ('Saree',       'SAR', '🥻', 72, 6),
    ('Kurta',       'KRT', '👘', 24, 7),
    ('Bedsheet',    'BED', '🛏', 24, 8),
    ('Towel',       'TWL', '🏖', 12, 9),
    ('Curtain',     'CRT', '🪟', 72, 10),
    ('Blanket',     'BLK', '🛋', 48, 11),
    ('Tie',         'TIE', '👔', 24, 12),
    ('Scarf',       'SCF', '🧣', 24, 13),
    ('Jeans',       'JNS', '👖', 24, 14),
    ('Sweater',     'SWT', '🧶', 48, 15),
    ('Coat',        'COT', '🥼', 72, 16),
    ('Shoes',       'SHO', '👟', 48, 17),
    ('Bag',         'BAG', '👜', 48, 18)
ON CONFLICT (code) DO NOTHING;
