#!/bin/sh
set -e

cd /var/www/html

echo "[seed] Waiting for wp-config.php..."
for i in $(seq 1 30); do
  if [ -f wp-config.php ]; then break; fi
  sleep 1
done

if ! wp core is-installed 2>/dev/null; then
  echo "[seed] Installing WordPress..."
  wp core install \
    --url="http://localhost:8081" \
    --title="GoPress Parity Showcase" \
    --admin_user="admin" \
    --admin_password="gopress_admin_pass" \
    --admin_email="admin@gopress.local" \
    --skip-email
fi

echo "[seed] Configuring permalinks..."
wp rewrite structure '/%year%/%monthnum%/%postname%/' --hard
wp rewrite flush --hard

echo "[seed] Activating Twenty Twenty-One GoPress Showcase child theme..."
wp theme activate twentytwentyone-showcase

echo "[seed] Activating target plugins (Hello Dolly, Akismet, Contact Form 7, ACF Free, Redirection, The SEO Framework)..."
wp plugin activate hello akismet contact-form-7 advanced-custom-fields redirection autodescription

echo "[seed] Installing Redirection custom database tables..."
wp redirection database install || true

echo "[seed] Seeding deterministic categories, tags, posts, pages, ACF fields, CF7 form, Redirection rules, and TSF SEO meta..."
wp eval-file /seed/seed-content.php

echo "[seed] Done! Oracle ready at http://localhost:8081"
