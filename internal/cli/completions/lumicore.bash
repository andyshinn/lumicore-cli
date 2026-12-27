# bash completion for lumicore. Works with bash 3.2 of macOS too.
_lumicore() {
    local line=${COMP_LINE:0:COMP_POINT} word cut i files='' tab=$'\t'
    local -a words=()
    COMPREPLY=()
    # bash splits words at = and : as well. Put them together again, up to the cursor.
    for ((i = 0; i <= COMP_CWORD; i++)); do
        word=${COMP_WORDS[i]}
        if [[ $i -gt 0 && $line != [[:space:]]* && -n $line ]]; then
            cut=${#words[@]}
            words[cut - 1]+=${line:0:${#word}}
        else
            line=${line#"${line%%[![:space:]]*}"}
            words[${#words[@]}]=${line:0:${#word}}
        fi
        line=${line:${#word}}
    done
    word=${words[${#words[@]} - 1]}
    words[${#words[@]} - 1]=+$word

    # bash only replaces what comes after the last of these characters.
    cut=''
    if [[ $word == *=* && $COMP_WORDBREAKS == *=* ]]; then
        cut=${word%"${word##*=}"}
    fi
    while IFS= read -r i; do
        if [[ $i == :files ]]; then
            files=1
            continue
        fi
        i=${i%%"$tab"*}
        COMPREPLY[${#COMPREPLY[@]}]="${i#"$cut"} "
    done < <(command lumicore __complete "${words[@]:1}" 2>/dev/null)

    if [[ -n $files ]]; then
        [[ $word == -*=* ]] && word=${word#*=}
        if compopt -o filenames +o nospace 2>/dev/null; then
            while IFS= read -r i; do
                COMPREPLY[${#COMPREPLY[@]}]=$i
            done < <(compgen -f -- "$word")
        else
            while IFS= read -r i; do
                if [[ -d $i ]]; then i=$(printf '%q/' "$i"); else i=$(printf '%q ' "$i"); fi
                COMPREPLY[${#COMPREPLY[@]}]=$i
            done < <(compgen -f -- "$word")
        fi
    fi
}
complete -o nospace -F _lumicore lumicore
