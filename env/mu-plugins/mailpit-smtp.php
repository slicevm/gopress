<?php
/**
 * Plugin Name: GoPress Dev Mailpit SMTP
 * Description: Routes wp_mail() through local Mailpit in the Docker parity environment.
 */
add_action('phpmailer_init', function ($phpmailer) {
    if (defined('GOPRESS_MAILPIT_HOST')) {
        $phpmailer->isSMTP();
        $phpmailer->Host = GOPRESS_MAILPIT_HOST;
        $phpmailer->Port = defined('GOPRESS_MAILPIT_PORT') ? GOPRESS_MAILPIT_PORT : 1025;
        $phpmailer->SMTPAuth = false;
        $phpmailer->SMTPAutoTLS = false;
    }
});
