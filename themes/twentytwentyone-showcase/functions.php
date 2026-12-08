<?php
/**
 * Twenty Twenty-One GoPress Showcase Child Theme functions.
 * Standard WordPress hooks only — runs identically on PHP WordPress and GoPress + SliceVM.
 */

add_action( 'wp_enqueue_scripts', 'gopress_showcase_enqueue_styles', 5 );
function gopress_showcase_enqueue_styles() {
	wp_enqueue_style(
		'twentytwentyone-parent-style',
		get_template_directory_uri() . '/style.css',
		array(),
		'2.9'
	);
	wp_enqueue_style(
		'twentytwentyone-showcase-style',
		get_stylesheet_uri(),
		array( 'twentytwentyone-parent-style' ),
		'1.0.0'
	);
}

/**
 * Render ACF Free custom fields (article_subtitle & reading_minutes) on posts
 * and Akismet status badge on single posts using standard WordPress filters.
 */
add_filter( 'the_content', 'gopress_showcase_render_plugin_integrations', 8 );
function gopress_showcase_render_plugin_integrations( $content ) {
	if ( get_post_type() !== 'post' ) {
		return $content;
	}

	$post_id  = get_the_ID();
	$subtitle = '';
	$minutes  = '';

	// Prefer ACF Free's get_field() when ACF is active; fall back to standard post meta.
	if ( function_exists( 'get_field' ) ) {
		$subtitle = get_field( 'article_subtitle', $post_id );
		$minutes  = get_field( 'reading_minutes', $post_id );
	}
	if ( empty( $subtitle ) ) {
		$subtitle = get_post_meta( $post_id, 'article_subtitle', true );
	}
	if ( empty( $minutes ) ) {
		$minutes = get_post_meta( $post_id, 'reading_minutes', true );
	}

	$prefix = '';
	if ( ! empty( $subtitle ) || ! empty( $minutes ) ) {
		$prefix .= '<aside class="gopress-acf-card" data-source="acf">';
		if ( ! empty( $subtitle ) ) {
			$prefix .= '<p class="acf-subtitle">' . esc_html( $subtitle ) . '</p>';
		}
		if ( ! empty( $minutes ) ) {
			$prefix .= '<p class="acf-meta">Estimated reading time: <strong>' . esc_html( $minutes ) . ' min</strong> &middot; Powered by ACF Free</p>';
		}
		$prefix .= '</aside>';
	}

	$suffix = '';
	if ( is_single() && class_exists( 'Akismet' ) ) {
		$suffix .= '<div class="gopress-akismet-badge">Comments on this article are protected by <strong>Akismet Anti-Spam</strong>.</div>';
	}

	return $prefix . $content . $suffix;
}
