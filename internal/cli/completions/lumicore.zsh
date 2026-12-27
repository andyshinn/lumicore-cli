#compdef lumicore
# zsh completion for lumicore.
_lumicore() {
    local line files
    local -a words_before proposals
    words_before=("${(@Q)words[2,CURRENT-1]}")
    while IFS= read -r line; do
        if [[ $line == :files ]]; then
            files=1
        else
            # _describe wants "word:description", with \: for a colon in the word.
            proposals+=("${${line%%$'\t'*}//:/\\:}${${(M)line:#*$'\t'*}:+:${line#*$'\t'}}")
        fi
    done < <(command lumicore __complete "${words_before[@]}" "+${(Q)PREFIX}" 2>/dev/null)
    if [[ -n $files ]]; then
        [[ $PREFIX == -*=* ]] && compset -P '*='
        _files
    elif (( $#proposals )); then
        _describe -V lumicore proposals
    else
        return 1
    fi
}

# As a file in $fpath it is the function itself. With eval it has to be registered.
if [[ $funcstack[1] == _lumicore ]]; then
    _lumicore "$@"
else
    compdef _lumicore lumicore
fi
