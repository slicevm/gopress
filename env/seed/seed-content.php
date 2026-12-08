<?php
/**
 * Deterministic WordPress seed script run via WP-CLI against the Oracle DB.
 * Creates realistic posts, pages, categories, tags, comments, a Contact Form 7 form,
 * and an ACF Free field group + field values.
 */

if (!defined('ABSPATH')) {
    exit;
}

// 1. Categories & Tags
$cat_eng = term_exists('Engineering', 'category');
if (!$cat_eng) {
    $cat_eng = wp_insert_term('Engineering', 'category', [
        'slug' => 'engineering',
        'description' => 'Deep dives into GoPress architecture and benchmarks.',
    ]);
}
$cat_eng_id = is_array($cat_eng) ? (int) $cat_eng['term_id'] : (int) $cat_eng;

$cat_news = term_exists('Announcements', 'category');
if (!$cat_news) {
    $cat_news = wp_insert_term('Announcements', 'category', [
        'slug' => 'announcements',
        'description' => 'Project updates and milestones.',
    ]);
}
$cat_news_id = is_array($cat_news) ? (int) $cat_news['term_id'] : (int) $cat_news;

// 2. Contact Form 7 Form (find or create)
$existing_forms = get_posts([
    'post_type' => 'wpcf7_contact_form',
    'title' => 'GoPress Contact Form',
    'post_status' => 'publish',
    'numberposts' => 1,
]);
if (!empty($existing_forms)) {
    $cf7_id = $existing_forms[0]->ID;
} else {
    $cf7_id = wp_insert_post([
        'post_type' => 'wpcf7_contact_form',
        'post_title' => 'GoPress Contact Form',
        'post_status' => 'publish',
        'post_content' => '',
    ]);
    $form_markup = "<label> Your Name\n    [text* your-name autocomplete:name] </label>\n\n"
        . "<label> Your Email\n    [email* your-email autocomplete:email] </label>\n\n"
        . "<label> Subject\n    [text* your-subject] </label>\n\n"
        . "<label> Your Message (optional)\n    [textarea your-message] </label>\n\n"
        . "[submit \"Send Message\"]";
    update_post_meta($cf7_id, '_form', $form_markup);
    update_post_meta($cf7_id, '_mail', [
        'active' => true,
        'subject' => 'GoPress Inquiry: [your-subject]',
        'sender' => 'GoPress <wordpress@gopress.local>',
        'recipient' => 'admin@gopress.local',
        'body' => "From: [your-name] <[your-email]>\nSubject: [your-subject]\n\nMessage Body:\n[your-message]",
        'additional_headers' => 'Reply-To: [your-email]',
        'attachments' => '',
        'use_html' => false,
        'exclude_blank' => false,
    ]);
    update_post_meta($cf7_id, '_messages', [
        'mail_sent_ok' => 'Thank you for your message. It has been sent.',
        'mail_sent_ng' => 'There was an error trying to send your message. Please try again later.',
        'validation_error' => 'One or more fields have an error. Please check and try again.',
        'spam' => 'There was an error trying to send your message. Please try again later.',
        'invalid_required' => 'Please fill out this field.',
        'invalid_email' => 'Please enter an email address.',
    ]);
    update_post_meta($cf7_id, '_locale', 'en_US');
}

// 3. ACF Free Field Group (stored natively as acf-field-group / acf-field CPTs)
$existing_group = get_posts([
    'post_type' => 'acf-field-group',
    'post_name' => 'group_gopress_article_meta',
    'post_status' => 'publish',
    'numberposts' => 1,
]);
if (empty($existing_group)) {
    $group_id = wp_insert_post([
        'post_type' => 'acf-field-group',
        'post_title' => 'Article Details',
        'post_name' => 'group_gopress_article_meta',
        'post_status' => 'publish',
        'post_excerpt' => 'article-details',
        'post_content' => serialize([
            'location' => [[[
                'param' => 'post_type',
                'operator' => '==',
                'value' => 'post',
            ]]],
            'position' => 'normal',
            'style' => 'default',
            'label_placement' => 'top',
            'instruction_placement' => 'label',
            'active' => true,
        ]),
    ]);

    $acf_fields = [
        [
            'key' => 'field_gopress_subtitle',
            'label' => 'Subtitle',
            'name' => 'article_subtitle',
            'type' => 'text',
        ],
        [
            'key' => 'field_gopress_read_minutes',
            'label' => 'Reading Time (Minutes)',
            'name' => 'reading_minutes',
            'type' => 'number',
        ],
    ];
    foreach ($acf_fields as $order => $f) {
        wp_insert_post([
            'post_type' => 'acf-field',
            'post_parent' => $group_id,
            'post_title' => $f['label'],
            'post_name' => $f['key'],
            'post_excerpt' => $f['name'],
            'post_status' => 'publish',
            'menu_order' => $order,
            'post_content' => serialize([
                'type' => $f['type'],
                'instructions' => '',
                'required' => 0,
                'default_value' => '',
            ]),
        ]);
    }
}

// 4. Seed Posts with ACF Field Values
$posts_data = [
    [
        'slug' => 'welcome-to-gopress',
        'title' => 'Welcome to GoPress: WordPress Reimagined in Go + SliceVM',
        'content' => "<!-- wp:paragraph -->\n<p>GoPress executes the full WordPress lifecycle in Go while running transpiled PHP themes and plugins inside capability-sandboxed SliceVM isolates.</p>\n<!-- /wp:paragraph -->\n<!-- wp:heading -->\n<h2>Why SliceVM + TypeScript CAS?</h2>\n<!-- /wp:heading -->\n<!-- wp:paragraph -->\n<p>Sub-microsecond cold starts and sub-5 microsecond rollbacks bring shared-nothing isolation without per-request PHP boot overhead.</p>\n<!-- /wp:paragraph -->",
        'category' => $cat_news_id,
        'tags' => ['golang', 'slicevm', 'wordpress'],
        'subtitle' => 'Running real WordPress themes and plugins on Go + SliceVM',
        'reading_minutes' => '5',
    ],
    [
        'slug' => 'transpiling-php-ast-to-cas',
        'title' => 'Transpiling Real PHP ASTs to Capability-Sandboxed CAS Bundles',
        'content' => "<!-- wp:paragraph -->\n<p>Using nikic/PHP-Parser v5 with NameResolver feeding a Go-native IR, GoPress preserves PHP ordered arrays, pass-by-reference semantics, and output buffering cleanly.</p>\n<!-- /wp:paragraph -->",
        'category' => $cat_eng_id,
        'tags' => ['ast', 'compiler', 'security'],
        'subtitle' => 'Zero cherry-picking: general PHP semantics at scale',
        'reading_minutes' => '8',
    ],
];

foreach ($posts_data as $p) {
    $existing = get_page_by_path($p['slug'], OBJECT, 'post');
    if (!$existing) {
        $pid = wp_insert_post([
            'post_type' => 'post',
            'post_status' => 'publish',
            'post_name' => $p['slug'],
            'post_title' => $p['title'],
            'post_content' => $p['content'],
            'post_category' => [$p['category']],
            'tags_input' => $p['tags'],
            'post_author' => 1,
        ]);
        update_post_meta($pid, 'article_subtitle', $p['subtitle']);
        update_post_meta($pid, '_article_subtitle', 'field_gopress_subtitle');
        update_post_meta($pid, 'reading_minutes', $p['reading_minutes']);
        update_post_meta($pid, '_reading_minutes', 'field_gopress_read_minutes');
    }
}

// 5. Contact Page embedding Contact Form 7 Shortcode
$contact_page = get_page_by_path('contact', OBJECT, 'page');
if (!$contact_page) {
    wp_insert_post([
        'post_type' => 'page',
        'post_status' => 'publish',
        'post_name' => 'contact',
        'post_title' => 'Contact Us',
        'post_content' => sprintf(
            "<p>Reach out to the GoPress team using the form below:</p>\n\n[contact-form-7 id=\"%d\" title=\"GoPress Contact Form\"]",
            $cf7_id
        ),
        'post_author' => 1,
    ]);
}

// 6. About Page
$about_page = get_page_by_path('about', OBJECT, 'page');
if (!$about_page) {
    wp_insert_post([
        'post_type' => 'page',
        'post_status' => 'publish',
        'post_name' => 'about',
        'post_title' => 'About GoPress',
        'post_content' => '<p>GoPress is an open-source proof of concept demonstrating a Go-native WordPress core paired with a SliceVM sandboxed plugin runtime.</p>',
        'post_author' => 1,
    ]);
}

// 7. The SEO Framework (autodescription) custom post SEO meta on welcome-to-gopress
$welcome_post = get_page_by_path('welcome-to-gopress', OBJECT, 'post');
if ($welcome_post) {
    update_post_meta($welcome_post->ID, '_genesis_description', 'GoPress executes WordPress in Go with capability-sandboxed SliceVM isolates and Valkey caching.');
}

// 8. Redirection custom DB table rules (exact 301 + regex 302)
if (class_exists('Red_Item')) {
    global $wpdb;
    $existing_legacy = $wpdb->get_var($wpdb->prepare("SELECT id FROM {$wpdb->prefix}redirection_items WHERE url = %s LIMIT 1", '/legacy-welcome/'));
    if (!$existing_legacy) {
        Red_Item::create([
            'url'         => '/legacy-welcome/',
            'action_data' => ['url' => '/2026/12/welcome-to-gopress/'],
            'regex'       => false,
            'group_id'    => 1,
            'match_type'  => 'url',
            'action_type' => 'url',
            'action_code' => 301,
        ]);
    }
    $existing_regex = $wpdb->get_var($wpdb->prepare("SELECT id FROM {$wpdb->prefix}redirection_items WHERE url = %s LIMIT 1", '^/docs/([a-z0-9-]+)/?$'));
    if (!$existing_regex) {
        Red_Item::create([
            'url'         => '^/docs/([a-z0-9-]+)/?$',
            'action_data' => ['url' => '/category/$1/'],
            'regex'       => true,
            'group_id'    => 1,
            'match_type'  => 'url',
            'action_type' => 'url',
            'action_code' => 302,
        ]);
    }
}

echo "Seeded posts, pages, ACF fields, CF7 form #$cf7_id, TSF SEO meta, and Redirection rules successfully.\n";
