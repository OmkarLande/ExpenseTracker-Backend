-- categories live in the database: built-ins (user_id NULL, ids 1-21 as before) plus each user's own.
CREATE TABLE IF NOT EXISTS categories (
    id         SERIAL PRIMARY KEY,
    user_id    BIGINT REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    type       SMALLINT NOT NULL,          -- 1 = expense, 2 = income
    icon_set   TEXT NOT NULL,
    icon_name  TEXT NOT NULL,
    icon_color TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_categories_user ON categories (user_id);

-- a user's edits to any category (built-in or own) and whether they hid it; hiding keeps old transactions readable
CREATE TABLE IF NOT EXISTS user_category_overrides (
    user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    category_id INT NOT NULL REFERENCES categories(id) ON DELETE CASCADE,
    name        TEXT,
    icon_set    TEXT,
    icon_name   TEXT,
    icon_color  TEXT,
    hidden      BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (user_id, category_id)
);

INSERT INTO categories (id, name, type, icon_set, icon_name, icon_color) VALUES
 (15, 'Salary', 2, 'MaterialIcons', 'attach-money', '#33C940'),
 (16, 'Freelancing', 2, 'MaterialIcons', 'work', '#33C940'),
 (17, 'Side Hustle', 2, 'FontAwesome5', 'coins', '#33C940'),
 (18, 'Investments', 2, 'FontAwesome5', 'chart-line', '#1976d2'),
 (19, 'Refunds', 2, 'FontAwesome5', 'money-bill-wave-alt', '#FFE416'),
 (20, 'Cashback', 2, 'MaterialIcons', 'card-giftcard', '#00bcd4'),
 (1, 'Entertainment', 1, 'MaterialIcons', 'movie', '#e040fb'),
 (2, 'Health', 1, 'MaterialIcons', 'local-hospital', '#FD4444'),
 (3, 'Clothing', 1, 'FontAwesome5', 'tshirt', '#8d6e63'),
 (4, 'Dining', 1, 'MaterialIcons', 'restaurant', '#FF7043'),
 (5, 'Groceries', 1, 'MaterialIcons', 'local-grocery-store', '#33C940'),
 (6, 'Utilities', 1, 'MaterialIcons', 'flash-on', '#ffa726'),
 (7, 'Rent', 1, 'FontAwesome5', 'home', '#1976d2'),
 (8, 'Transportation', 1, 'Ionicons', 'car', '#29B6F6'),
 (9, 'Education', 1, 'MaterialIcons', 'school', '#3949ab'),
 (10, 'Gifts', 1, 'MaterialIcons', 'card-giftcard', '#f06292'),
 (11, 'Travel', 1, 'FontAwesome5', 'plane', '#00bcd4'),
 (12, 'Food', 1, 'MaterialIcons', 'fastfood', '#ff9800'),
 (13, 'Bills', 1, 'FontAwesome5', 'receipt', '#607d8b'),
 (14, 'Miscellaneous', 1, 'Ionicons', 'ellipsis-horizontal', '#90A4AE'),
 (21, 'Others', 1, 'Ionicons', 'help-circle', '#90A4AE')
ON CONFLICT (id) DO NOTHING;

-- users' own categories start at 101
SELECT setval(pg_get_serial_sequence('categories', 'id'), 100);
