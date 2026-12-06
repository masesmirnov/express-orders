-- +goose Up
UPDATE products SET name = 'Молоко 3,2%', category = 'dairy', image = 'milk', weight = '930 мл' WHERE name = 'Молоко 3,2% 930 мл';
UPDATE products SET name = 'Масло сливочное 82,5%', category = 'dairy', image = 'butter', weight = '180 г' WHERE name = 'Масло сливочное 82,5% 180 г';
UPDATE products SET name = 'Сыр российский', category = 'dairy', image = 'cheese', weight = '200 г' WHERE name = 'Сыр российский 200 г';
UPDATE products SET name = 'Яйцо куриное С1', category = 'dairy', image = 'eggs', weight = '10 шт' WHERE name = 'Яйцо куриное С1, 10 шт';
UPDATE products SET name = 'Бананы', category = 'produce', image = 'bananas', weight = '1 кг' WHERE name = 'Бананы, 1 кг';
UPDATE products SET name = 'Хлеб бородинский', category = 'bakery', image = 'borodinsky', weight = '400 г' WHERE name = 'Хлеб бородинский нарезка';
UPDATE products SET name = 'Пельмени домашние', category = 'ready', image = 'pelmeni', weight = '800 г' WHERE name = 'Пельмени домашние 800 г';
UPDATE products SET name = 'Кофе молотый арабика', category = 'grocery', image = 'coffee', weight = '250 г' WHERE name = 'Кофе молотый арабика 250 г';
UPDATE products SET name = 'Вода питьевая', category = 'drinks', image = 'water', weight = '5 л' WHERE name = 'Вода питьевая негазированная 5 л';
UPDATE products SET name = 'Шоколад тёмный 72%', category = 'sweets', image = 'dark-chocolate', weight = '90 г' WHERE name = 'Шоколад тёмный 72% 90 г';

INSERT INTO products (name, price, stock, category, image, weight) VALUES
    ('Кефир 1%', 7990, 20, 'dairy', 'kefir', '900 мл'),
    ('Йогурт греческий', 6490, 20, 'dairy', 'yogurt', '250 г'),
    ('Творог 5%', 12990, 20, 'dairy', 'cottage-cheese', '300 г'),
    ('Сметана 20%', 10990, 20, 'dairy', 'sour-cream', '300 г'),
    ('Яблоки красные', 15990, 20, 'produce', 'apples', '1 кг'),
    ('Апельсины', 17990, 20, 'produce', 'oranges', '1 кг'),
    ('Томаты розовые', 24990, 20, 'produce', 'tomatoes', '500 г'),
    ('Огурцы гладкие', 12990, 20, 'produce', 'cucumbers', '500 г'),
    ('Морковь мытая', 6990, 20, 'produce', 'carrots', '1 кг'),
    ('Виноград тёмный', 22990, 2, 'produce', 'grapes', '500 г'),
    ('Лимоны', 9990, 20, 'produce', 'lemons', '3 шт'),
    ('Батон нарезной', 4990, 20, 'bakery', 'baton', '400 г'),
    ('Багет французский', 6990, 20, 'bakery', 'baguette', '250 г'),
    ('Чиабатта', 8990, 20, 'bakery', 'ciabatta', '300 г'),
    ('Круассан сливочный', 12990, 20, 'bakery', 'croissants', '2 шт'),
    ('Лаваш тонкий', 4490, 20, 'bakery', 'lavash', '200 г'),
    ('Булочки с маком', 7990, 20, 'bakery', 'poppy-buns', '4 шт'),
    ('Хлебцы ржаные', 8990, 20, 'bakery', 'crispbread', '200 г'),
    ('Филе куриное', 32990, 20, 'meat', 'chicken-fillet', '700 г'),
    ('Фарш говяжий', 28990, 20, 'meat', 'minced-beef', '400 г'),
    ('Стейк из свинины', 34990, 20, 'meat', 'pork-steak', '500 г'),
    ('Форель охлаждённая', 59990, 0, 'meat', 'trout', '300 г'),
    ('Сёмга слабосолёная', 44990, 20, 'meat', 'salmon', '150 г'),
    ('Сосиски молочные', 24990, 20, 'meat', 'sausages', '400 г'),
    ('Бекон сырокопчёный', 21990, 20, 'meat', 'bacon', '150 г'),
    ('Котлеты куриные', 26990, 20, 'meat', 'chicken-patties', '400 г'),
    ('Борщ с говядиной', 18990, 20, 'ready', 'borscht', '300 г'),
    ('Плов с курицей', 22990, 20, 'ready', 'plov', '300 г'),
    ('Салат цезарь', 24990, 20, 'ready', 'caesar', '200 г'),
    ('Сырники со сметаной', 19990, 20, 'ready', 'syrniki', '200 г'),
    ('Суп куриный с лапшой', 16990, 20, 'ready', 'chicken-soup', '300 г'),
    ('Блинчики с творогом', 17990, 20, 'ready', 'blini', '300 г'),
    ('Оливье с курицей', 15990, 20, 'ready', 'olivier', '200 г'),
    ('Спагетти', 8990, 20, 'grocery', 'spaghetti', '450 г'),
    ('Рис длиннозёрный', 12990, 20, 'grocery', 'rice', '900 г'),
    ('Гречка ядрица', 9990, 20, 'grocery', 'buckwheat', '900 г'),
    ('Масло оливковое', 69990, 20, 'grocery', 'olive-oil', '500 мл'),
    ('Томаты в собственном соку', 11990, 20, 'grocery', 'canned-tomatoes', '400 г'),
    ('Мёд цветочный', 32990, 20, 'grocery', 'honey', '350 г'),
    ('Чай чёрный', 18990, 20, 'grocery', 'black-tea', '100 г'),
    ('Сок апельсиновый', 15990, 20, 'drinks', 'orange-juice', '1 л'),
    ('Морс клюквенный', 13990, 20, 'drinks', 'cranberry-mors', '1 л'),
    ('Лимонад классический', 8990, 20, 'drinks', 'lemonade', '500 мл'),
    ('Вода газированная', 6990, 20, 'drinks', 'sparkling-water', '330 мл'),
    ('Квас хлебный', 11990, 20, 'drinks', 'kvass', '1 л'),
    ('Холодный чай с лимоном', 9990, 20, 'drinks', 'iced-tea', '500 мл'),
    ('Кола без сахара', 7990, 20, 'drinks', 'cola', '330 мл'),
    ('Шоколад молочный', 10990, 20, 'sweets', 'milk-chocolate', '90 г'),
    ('Печенье овсяное', 9990, 20, 'sweets', 'oat-cookies', '300 г'),
    ('Чипсы с солью', 14990, 20, 'sweets', 'chips', '140 г'),
    ('Орехи кешью', 32990, 20, 'sweets', 'cashews', '150 г'),
    ('Варенье малиновое', 24990, 20, 'sweets', 'raspberry-jam', '350 г'),
    ('Мороженое пломбир', 27990, 20, 'sweets', 'ice-cream', '400 г'),
    ('Зефир ванильный', 15990, 20, 'sweets', 'zefir', '250 г');

-- +goose Down
DELETE FROM products
WHERE image IN (
    'kefir',
    'yogurt',
    'cottage-cheese',
    'sour-cream',
    'apples',
    'oranges',
    'tomatoes',
    'cucumbers',
    'carrots',
    'grapes',
    'lemons',
    'baton',
    'baguette',
    'ciabatta',
    'croissants',
    'lavash',
    'poppy-buns',
    'crispbread',
    'chicken-fillet',
    'minced-beef',
    'pork-steak',
    'trout',
    'salmon',
    'sausages',
    'bacon',
    'chicken-patties',
    'borscht',
    'plov',
    'caesar',
    'syrniki',
    'chicken-soup',
    'blini',
    'olivier',
    'spaghetti',
    'rice',
    'buckwheat',
    'olive-oil',
    'canned-tomatoes',
    'honey',
    'black-tea',
    'orange-juice',
    'cranberry-mors',
    'lemonade',
    'sparkling-water',
    'kvass',
    'iced-tea',
    'cola',
    'milk-chocolate',
    'oat-cookies',
    'chips',
    'cashews',
    'raspberry-jam',
    'ice-cream',
    'zefir'
);

UPDATE products SET name = 'Молоко 3,2% 930 мл' WHERE image = 'milk';
UPDATE products SET name = 'Масло сливочное 82,5% 180 г' WHERE image = 'butter';
UPDATE products SET name = 'Сыр российский 200 г' WHERE image = 'cheese';
UPDATE products SET name = 'Яйцо куриное С1, 10 шт' WHERE image = 'eggs';
UPDATE products SET name = 'Бананы, 1 кг' WHERE image = 'bananas';
UPDATE products SET name = 'Хлеб бородинский нарезка' WHERE image = 'borodinsky';
UPDATE products SET name = 'Пельмени домашние 800 г' WHERE image = 'pelmeni';
UPDATE products SET name = 'Кофе молотый арабика 250 г' WHERE image = 'coffee';
UPDATE products SET name = 'Вода питьевая негазированная 5 л' WHERE image = 'water';
UPDATE products SET name = 'Шоколад тёмный 72% 90 г' WHERE image = 'dark-chocolate';
