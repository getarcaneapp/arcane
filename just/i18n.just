set working-directory := '..'

[default]
[private]
list:
    @{{ just_executable() }} --justfile {{ justfile() }} --list i18n

# Add a locale. Example: just i18n add es "Español"
[script('bash')]
add locale native_name settings="frontend/project.inlang/settings.json" picker="frontend/src/lib/components/locale-picker.svelte" messages_dir="frontend/messages" base_locale="en":
    set -euo pipefail

    settings_path="{{ settings }}"
    picker_path="{{ picker }}"
    messages_dir="{{ messages_dir }}"
    base_locale="{{ base_locale }}"
    base_file="${messages_dir}/${base_locale}.json"
    target_file="${messages_dir}/{{ locale }}.json"

    if [ ! -f "$settings_path" ]; then
        echo "Settings file not found: $settings_path"
        exit 1
    fi

    if [ ! -f "$picker_path" ]; then
        echo "Locale picker file not found: $picker_path"
        exit 1
    fi

    if [ ! -f "$base_file" ]; then
        echo "Base messages file not found: $base_file"
        exit 1
    fi

    if ! command -v jq >/dev/null 2>&1; then
        echo "jq is required to update $settings_path"
        exit 1
    fi

    jq_tab="--tab"
    if ! jq --tab -n '{}' >/dev/null 2>&1; then
        jq_tab=""
    fi

    settings_tmp="$(mktemp)"
    jq $jq_tab --arg locale "{{ locale }}" \
        '.locales |= ( . + [$locale] | unique | sort_by(ascii_downcase) )' \
        "$settings_path" > "$settings_tmp"
    mv "$settings_tmp" "$settings_path"

    if ! command -v rg >/dev/null 2>&1; then
        echo "rg (ripgrep) is required to update $picker_path"
        exit 1
    fi

    start_line="$(rg -n -F "const locales: Record<string, string> = {" "$picker_path" | head -n1 | cut -d: -f1 || true)"
    if [ -z "$start_line" ]; then
        echo "Unable to find locales map in $picker_path"
        exit 1
    fi

    end_line="$(awk -v s="$start_line" 'NR>=s && $0 ~ /^[[:space:]]*};/ { print NR; exit }' "$picker_path")"
    if [ -z "$end_line" ]; then
        echo "Unable to find end of locales map in $picker_path"
        exit 1
    fi

    const_indent="$(sed -n "${start_line}p" "$picker_path" | sed -E 's/^([[:space:]]*).*/\1/')"
    entry_indent="$(sed -n "$((start_line+1)),$((end_line-1))p" "$picker_path" | awk 'NF { match($0, /^[[:space:]]*/); print substr($0, RSTART, RLENGTH); exit }')"
    if [ -z "$entry_indent" ]; then
        entry_indent="${const_indent}\t"
    fi

    entries_tmp="$(mktemp)"
    while IFS= read -r line; do
        if [[ $line =~ ^[[:space:]]*\'?([^\'\":]+)\'?[[:space:]]*:[[:space:]]*\'(.*)\'[[:space:]]*,?[[:space:]]*$ ]]; then
            key="${BASH_REMATCH[1]}"
            value="${BASH_REMATCH[2]}"
            if [ "$key" != "{{ locale }}" ]; then
                printf '%s\t%s\n' "$key" "$value" >> "$entries_tmp"
            fi
        fi
    done < <(sed -n "$((start_line+1)),$((end_line-1))p" "$picker_path")

    printf '%s\t%s\n' "{{ locale }}" "{{ native_name }}" >> "$entries_tmp"

    mapfile -t sorted_entries < <(LC_ALL=C sort -f -t $'\t' -k1,1 "$entries_tmp")
    rm -f "$entries_tmp"

    new_block="${const_indent}const locales: Record<string, string> = {"
    new_block+=$'\n'
    entry_count="${#sorted_entries[@]}"
    entry_index=0
    for entry in "${sorted_entries[@]}"; do
        IFS=$'\t' read -r key value <<< "$entry"
        [ -z "$key" ] && continue
        entry_index=$((entry_index + 1))
        if [[ $key =~ ^[A-Za-z_$][A-Za-z0-9_$]*$ ]]; then
            out_key="$key"
        else
            esc_key="${key//\\/\\\\}"
            esc_key="${esc_key//\'/\\\'}"
            out_key="'${esc_key}'"
        fi
        esc_value="${value//\\/\\\\}"
        esc_value="${esc_value//\'/\\\'}"
        comma=","
        [ "$entry_index" -eq "$entry_count" ] && comma=""
        new_block+="${entry_indent}${out_key}: '${esc_value}'${comma}"
        new_block+=$'\n'
    done
    new_block+="${const_indent}};"

    block_tmp="$(mktemp)"
    printf '%s\n' "$new_block" > "$block_tmp"

    picker_tmp="$(mktemp)"
    sed -n "1,$((start_line-1))p" "$picker_path" > "$picker_tmp"
    cat "$block_tmp" >> "$picker_tmp"
    tail -n "+$((end_line+1))" "$picker_path" >> "$picker_tmp"
    mv "$picker_tmp" "$picker_path"
    rm -f "$block_tmp"

    formatting_path="frontend/src/lib/utils/formatting.ts"
    zod_locales_dir="frontend/node_modules/zod/v4/locales"

    if [ ! -f "$formatting_path" ]; then
        echo "Warning: $formatting_path not found; add the zod locale loader for '{{ locale }}' manually."
    else
        f_start="$(rg -n -F "const zodLocaleLoaders" "$formatting_path" | head -n1 | cut -d: -f1 || true)"
        f_end=""
        if [ -n "$f_start" ]; then
            f_end="$(awk -v s="$f_start" 'NR>s && $0 ~ /^[[:space:]]*};/ { print NR; exit }' "$formatting_path")"
        fi

        if [ -z "$f_start" ] || [ -z "$f_end" ]; then
            echo "Warning: unable to find zodLocaleLoaders in $formatting_path; add '{{ locale }}' manually."
        elif sed -n "$((f_start + 1)),$((f_end - 1))p" "$formatting_path" | grep -qE "^[[:space:]]*'?{{ locale }}'?[[:space:]]*:"; then
            echo "zod locale loader for '{{ locale }}' already present in $formatting_path"
        else
            zod_mod="{{ locale }}"
            if [ -d "$zod_locales_dir" ]; then
                if [ ! -f "${zod_locales_dir}/${zod_mod}.js" ]; then
                    base_lang="${zod_mod%%-*}"
                    if [ "$base_lang" != "$zod_mod" ] && [ -f "${zod_locales_dir}/${base_lang}.js" ]; then
                        echo "zod has no '${zod_mod}' locale; mapping it to '${base_lang}', as pt-PT maps to pt."
                        zod_mod="$base_lang"
                    else
                        zod_mod=""
                    fi
                fi
            else
                echo "Note: $zod_locales_dir not found; assuming zod ships a '{{ locale }}' locale."
            fi

            if [ -z "$zod_mod" ]; then
                echo "Warning: zod ships no locale for '{{ locale }}'."
                echo "         zodLocaleLoaders is typed Record<Exclude<Locale, 'en'>, ...>, so TypeScript needs"
                echo "         an entry: add one by hand mapping '{{ locale }}' to the closest zod locale."
            else
                f_entries="$(mktemp)"
                while IFS= read -r line; do
                    if [[ $line =~ ^[[:space:]]*\'?([^\'\":]+)\'?[[:space:]]*:.*zod/v4/locales/([A-Za-z0-9-]+)\.js ]]; then
                        key="${BASH_REMATCH[1]}"
                        mod="${BASH_REMATCH[2]}"
                        if [ "$key" != "{{ locale }}" ]; then
                            printf '%s\t%s\n' "$key" "$mod" >> "$f_entries"
                        fi
                    fi
                done < <(sed -n "$((f_start + 1)),$((f_end - 1))p" "$formatting_path")
                printf '%s\t%s\n' "{{ locale }}" "$zod_mod" >> "$f_entries"

                mapfile -t f_sorted < <(LC_ALL=C sort -f -t $'\t' -k1,1 "$f_entries")
                rm -f "$f_entries"

                f_const_indent="$(sed -n "${f_start}p" "$formatting_path" | sed -E 's/^([[:space:]]*).*/\1/')"
                f_entry_indent="$(sed -n "$((f_start + 1)),$((f_end - 1))p" "$formatting_path" | awk 'NF { match($0, /^[[:space:]]*/); print substr($0, RSTART, RLENGTH); exit }')"
                if [ -z "$f_entry_indent" ]; then
                    f_entry_indent="${f_const_indent}	"
                fi

                f_block="$(sed -n "${f_start}p" "$formatting_path")"
                f_block+=$'\n'
                f_count="${#f_sorted[@]}"
                f_index=0
                for entry in "${f_sorted[@]}"; do
                    IFS=$'\t' read -r key mod <<< "$entry"
                    [ -z "$key" ] && continue
                    f_index=$((f_index + 1))
                    if [[ $key =~ ^[A-Za-z_$][A-Za-z0-9_$]*$ ]]; then
                        out_key="$key"
                    else
                        out_key="'${key}'"
                    fi
                    f_comma=","
                    [ "$f_index" -eq "$f_count" ] && f_comma=""
                    f_block+="${f_entry_indent}${out_key}: () => import('zod/v4/locales/${mod}.js')${f_comma}"
                    f_block+=$'\n'
                done
                f_block+="${f_const_indent}};"

                f_tmp="$(mktemp)"
                sed -n "1,$((f_start - 1))p" "$formatting_path" > "$f_tmp"
                printf '%s\n' "$f_block" >> "$f_tmp"
                tail -n "+$((f_end + 1))" "$formatting_path" >> "$f_tmp"
                mv "$f_tmp" "$formatting_path"
                echo "Added zod locale loader for '{{ locale }}' to $formatting_path"
            fi
        fi
    fi

    if [ -f "$target_file" ]; then
        echo "Messages file already exists, not overwriting: $target_file"
    else
        cp "$base_file" "$target_file"
        echo "Created messages file: $target_file"
    fi
